"""RPM scriptlets, embedded after the common Linux maintenance operations."""
import fcntl
import os
from pathlib import Path
import select
import signal
import stat
import subprocess
import time

APP = Path('/usr/lib64/sidravia')
GATE = Path('/run/sidravia/rpm.lock')
NAMES = ('sidravia_gui', 'sidraviad', 'sidraviactl', 'sidraviamanager', 'sidraviaupdater')
MANAGER = 'rpm'


def targets():
    if not APP.exists():
        return []
    if not marker_matches(APP, MANAGER):
        raise RuntimeError('installed package identity unavailable')
    directory = identity(APP)
    paths = [APP / name for name in NAMES]
    if (APP / 'gui-runtime/sidravia_gui').is_file():
        paths.append(APP / 'gui-runtime/sidravia_gui')

    def optional(path):
        # The pre-manager RPM had only CTL and the daemon. An executable
        # still running from an absent path continues to block maintenance.
        return path.name in ('sidraviaupdater', 'sidraviamanager') or (
            path.name == 'sidravia_gui' and marker_matches(APP, MANAGER, '-core'))

    return process_targets(APP, directory, paths, allow_missing=optional)


def resume_verified_package(uids):
    if not uids:
        return
    for package in ('sidravia', 'sidravia-core'):
        verified = subprocess.run(
            ['/usr/bin/rpm', '-V', '--nosignature', package],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            timeout=30, check=False)
        if verified.returncode == 0:
            break
    else:
        for uid in uids:
            report_user_failure(MANAGER, uid, 'recovery skipped because the installed RPM failed verification')
        return
    for uid in uids:
        try:
            observed = user_service(uid, 'show', '-p', 'ExecStart,FragmentPath')
            values = dict(line.split('=', 1) for line in observed.splitlines())
            if not service_uses_installation(APP, values, service_registration(uid)):
                report_user_failure(MANAGER, uid, 'recovery skipped because the registration changed')
                continue
            if not start_and_probe_user_service(APP, MANAGER, uid):
                report_user_failure(MANAGER, uid, 'user service did not reach IPC readiness after the package transaction')
        except (RuntimeError, OSError, subprocess.SubprocessError):
            report_user_failure(MANAGER, uid, 'could not restore or verify the user service after the package transaction')


def require_cooperative_installation():
    if marker_matches(APP, MANAGER, '-lifecycle'):
        return
    entries = targets()
    for _, fd in entries:
        os.close(fd)
    if entries:
        raise RuntimeError('early prototype is running; exit that legacy installation before this one-time upgrade')


def transaction_busy(fd):
    try:
        fcntl.lockf(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        return True
    fcntl.lockf(fd, fcntl.LOCK_UN)
    return False


def wait_for_transaction_exit(parent, transaction, waiter):
    while alive(parent):
        try:
            if not transaction_busy(transaction):
                break
        except OSError:
            # Uncertain transaction state must fail closed until its host
            # exits, never free the startup gate while files may change.
            waiter.poll()
            break
        waiter.poll(100)


def hold_until_transaction_exits(lock, parent, transaction, resume=(), leases=(), erase_cli=None):
    """A tiny orphan owns only kernel descriptors, not a product lifecycle."""
    ready_read, ready_write = os.pipe2(os.O_CLOEXEC)
    child = os.fork()
    if child:
        os.close(ready_write)
        try:
            readable, _, _ = select.select([ready_read], [], [], 3)
            if not readable or os.read(ready_read, 1) != b'R':
                os.kill(child, signal.SIGTERM)
                os.waitpid(child, 0)
                raise RuntimeError('maintenance guard did not become ready')
        finally:
            os.close(ready_read)
        return
    os.close(ready_read)
    try:
        os.setsid()
        null = os.open('/dev/null', os.O_RDWR)
        for fd in (0, 1, 2):
            os.dup2(null, fd)
        for item in list(Path('/proc/self/fd').iterdir()):
            fd = int(item.name)
            if fd > 2 and fd not in (lock, parent, transaction, ready_write, erase_cli, *leases):
                try:
                    os.close(fd)
                except OSError:
                    pass
        waiter = select.poll()
        waiter.register(parent, select.POLLIN)
        os.write(ready_write, b'R')
        os.close(ready_write)
        wait_for_transaction_exit(parent, transaction, waiter)
        if erase_cli is not None:
            held_gate = os.fstat(lock)
            held_gate_identity = (held_gate.st_dev, held_gate.st_ino)
            # Keep the startup gate through erase cleanup. A fresh Sidravia
            # pre-install already has a five-second bound on this lock and
            # fails before writing files if it races this cleanup.
            for lease in leases:
                os.close(lease)
            deadline = time.monotonic() + 30
            while True:
                try:
                    fcntl.lockf(transaction, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    break
                except BlockingIOError:
                    if time.monotonic() >= deadline:
                        report_user_failure(MANAGER, 0, 'erase cleanup could not obtain the RPM transaction lock')
                        return
                    time.sleep(.1)
            if not (APP / 'sidravia.rpm').exists():
                # Check and remove the gate only while the RPM database lock
                # prevents another transaction from needing or replacing it.
                try:
                    installed_gate = GATE.lstat()
                    if (installed_gate.st_dev, installed_gate.st_ino) == held_gate_identity:
                        GATE.unlink()
                except FileNotFoundError:
                    pass
                cleanup_erased_registration(MANAGER, erase_cli)
                return
            fcntl.lockf(transaction, fcntl.LOCK_UN)
        os.close(lock)
        if not transaction_busy(transaction):
            resume_verified_package(resume)
    except BaseException:
        os._exit(1)
    finally:
        os._exit(0)


def quiesce(remove=False):
    lock = parent = transaction = erase_cli = None
    stopped = []
    leases = []
    try:
        if os.geteuid() != 0:
            raise RuntimeError('RPM maintenance requires the transaction root')
        parent = os.pidfd_open(os.getppid())
        transaction = os.open('/usr/lib/sysimage/rpm/.rpm.lock', os.O_RDWR | os.O_CLOEXEC | os.O_NOFOLLOW)
        tx = os.fstat(transaction)
        if not stat.S_ISREG(tx.st_mode) or tx.st_uid != 0 or tx.st_mode & 0o022 or not transaction_busy(transaction):
            raise RuntimeError('cannot verify the active RPM transaction lock')
        GATE.parent.mkdir(mode=0o755, parents=True, exist_ok=True)
        directory = GATE.parent.lstat()
        if not stat.S_ISDIR(directory.st_mode) or directory.st_uid != 0 or directory.st_mode & 0o022:
            raise RuntimeError('maintenance directory ownership conflict')
        lock = os.open(GATE, os.O_CREAT | os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC, 0o644)
        info = os.fstat(lock)
        if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_size or info.st_mode & 0o022:
            raise RuntimeError('maintenance lock ownership conflict')
        deadline = time.monotonic() + 5
        while True:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                break
            except BlockingIOError:
                if time.monotonic() >= deadline:
                    raise RuntimeError('another package operation or startup is active')
                time.sleep(.05)
        require_cooperative_installation()
        stop_managed_daemons(APP, targets, stopped, leases)
        stop_group(targets, True, 15)
        stop_group(targets, False, 10)
        remaining = targets()
        for _, fd in remaining:
            os.close(fd)
        if remaining:
            raise RuntimeError('application restarted during maintenance')
        if remove:
            erase_cli = os.open(APP / 'sidraviactl', os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC)
            info = os.fstat(erase_cli)
            if not stat.S_ISREG(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
                raise RuntimeError('cannot establish ownership of the erase cleanup program')
        hold_until_transaction_exits(lock, parent, transaction, stopped, leases, erase_cli)
        return 0
    except (OSError, RuntimeError, subprocess.SubprocessError) as error:
        if stopped and lock is not None and parent is not None and transaction is not None:
            try:
                hold_until_transaction_exits(lock, parent, transaction, stopped, leases)
            except (OSError, RuntimeError):
                pass
        # Static reasons only; never echo process command lines or user data.
        if isinstance(error, RuntimeError):
            print('Sidravia maintenance: ' + str(error), flush=True)
        else:
            print('Sidravia maintenance failed; package operation must stop.', flush=True)
        return 1
    finally:
        for lease in leases:
            os.close(lease)
        if erase_cli is not None:
            os.close(erase_cli)
        if lock is not None:
            os.close(lock)
        if parent is not None:
            os.close(parent)
        if transaction is not None:
            os.close(transaction)
