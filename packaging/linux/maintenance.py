"""Shared Linux maintenance operations embedded into the package callbacks."""
import contextlib
import fcntl
import os
import pwd
import subprocess
from pathlib import Path
import select
import signal
import stat
import time


def marker_matches(app, manager, suffix=''):
    marker = app / f'sidravia.{manager}{suffix}'
    return marker.is_file() and marker.read_text() == f'sidravia-{manager}{suffix}-v1\n'


def identity(path):
    s = path.stat()
    return s.st_dev, s.st_ino


def alive(fd):
    p = select.poll()
    p.register(fd, select.POLLIN)
    return not p.poll(0)


def process_targets(app, directory, paths, *, allow_missing):
    candidate_paths = {str(path) for path in paths}
    expected = {}
    for path in paths:
        try:
            expected[str(path)] = identity(path)
        except FileNotFoundError:
            if not allow_missing(path):
                raise
    found = []
    try:
        for proc in Path('/proc').iterdir():
            if not proc.name.isdigit():
                continue
            fd = None
            try:
                exe = os.readlink(proc / 'exe').removesuffix(' (deleted)')
                if exe not in candidate_paths:
                    continue
                # Another mount/root may have the same pathname. Match the
                # installation directory and executable object, never the name.
                if identity(proc / 'root' / app.relative_to('/')) != directory:
                    continue
                name = Path(exe).name
                fd = os.pidfd_open(int(proc.name))
                if not alive(fd):
                    os.close(fd)
                    fd = None
                    continue
                if exe not in expected or identity(proc / 'exe') != expected[exe]:
                    os.close(fd)
                    fd = None
                    raise RuntimeError('an older executable generation is still active')
                found.append((name, fd))
                fd = None
            except PermissionError:
                if fd is not None:
                    os.close(fd)
                raise RuntimeError('process visibility is restricted; cannot prove installation is stopped')
            except (FileNotFoundError, ProcessLookupError):
                if fd is not None:
                    os.close(fd)
    except BaseException:
        for _, fd in found:
            os.close(fd)
        raise
    return found


def account_command(uid, command, timeout, stdout=subprocess.PIPE):
    account = pwd.getpwuid(uid)
    runtime = f'/run/user/{uid}'
    return subprocess.run(
        command, user=uid, group=account.pw_gid, extra_groups=[], cwd='/',
        env={'HOME': account.pw_dir, 'PATH': '/usr/bin', 'LC_ALL': 'C',
             'XDG_RUNTIME_DIR': runtime, 'DBUS_SESSION_BUS_ADDRESS': f'unix:path={runtime}/bus'},
        stdout=stdout, stderr=subprocess.DEVNULL,
        text=True, timeout=timeout, check=False)


def user_service(uid, *args, timeout=20):
    result = account_command(
        uid, ['/usr/bin/systemctl', '--user', '--no-ask-password',
              *args, 'sidravia.service'], timeout)
    if result.returncode != 0:
        raise RuntimeError('cannot coordinate the registered user service')
    return result.stdout.strip()


def wait_for_service_ipc(app, manager, uid):
    def state():
        observed = user_service(uid, 'show', '-p', 'ActiveState,MainPID,InvocationID', timeout=2)
        return dict(line.split('=', 1) for line in observed.splitlines())

    deadline = time.monotonic() + 12
    while time.monotonic() < deadline:
        observed = state()
        pid = observed.get('MainPID', '')
        invocation = observed.get('InvocationID', '')
        if observed.get('ActiveState') in ('inactive', 'failed'):
            return False
        if observed.get('ActiveState') == 'active' and pid.isdigit() and int(pid) > 0 and invocation:
            probe = account_command(uid, [str(app / 'sidraviactl'), f'{manager}-user-service-ready', pid],
                                    2, stdout=subprocess.DEVNULL)
            if probe.returncode == 0 and state() == observed:
                return True
        time.sleep(.2)
    return False


def service_registration(uid):
    return Path(pwd.getpwuid(uid).pw_dir) / '.config/systemd/user/sidravia.service'


def service_uses_installation(app, values, expected):
    return (values.get('FragmentPath') == str(expected)
            and values.get('ExecStart', '').startswith(f'{{ path={app / "sidraviad"} ;'))


def acquire_service_lease(uid, unit):
    lease = os.open(unit.parent, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
    try:
        info = os.fstat(lease)
        if info.st_uid != uid or info.st_mode & 0o022:
            raise RuntimeError('invalid user service directory ownership')
        fcntl.flock(lease, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BaseException:
        os.close(lease)
        raise
    return lease


def stop_managed_daemons(app, scan, stopped, leases, before_stop=None):
    entries = scan()
    try:
        for name, fd in entries:
            if name != 'sidraviad' or not alive(fd):
                continue
            fields = dict(line.split(':', 1) for line in
                          Path(f'/proc/self/fdinfo/{fd}').read_text().splitlines())
            pid = int(fields['Pid'])
            proc = Path(f'/proc/{pid}')
            if not any(line.endswith('/sidravia.service')
                       for line in (proc / 'cgroup').read_text().splitlines()):
                continue
            uid = proc.stat().st_uid
            if uid == 0:
                raise RuntimeError('invalid Sidravia user service owner')
            expected = service_registration(uid)
            leases.append(acquire_service_lease(uid, expected))
            observed = user_service(uid, 'show', '-p', 'MainPID,FragmentPath,DropInPaths,ExecStart')
            values = dict(line.split('=', 1) for line in observed.splitlines())
            if (values.get('MainPID') != str(pid)
                    or not service_uses_installation(app, values, expected)
                    or any(Path(path).parent != Path('/usr/lib/systemd/user/service.d')
                           for path in values.get('DropInPaths', '').split())
                    or not alive(fd)):
                raise RuntimeError('could not establish registered service ownership')
            if before_stop is not None:
                before_stop(uid, expected)
            user_service(uid, 'stop')
            stopped.append(uid)
            if alive(fd):
                raise RuntimeError('registered user service did not stop')
            observed = user_service(uid, 'show', '-p', 'ActiveState,Result,ExecMainCode,ExecMainStatus')
            values = dict(line.split('=', 1) for line in observed.splitlines())
            if (values.get('ActiveState') != 'inactive'
                    or values.get('Result') != 'success'
                    or values.get('ExecMainCode') not in ('0', '1')
                    or values.get('ExecMainStatus') != '0'):
                raise RuntimeError('registered user service did not exit normally')
    finally:
        for _, fd in entries:
            os.close(fd)


def start_and_probe_user_service(app, manager, uid):
    try:
        user_service(uid, 'start')
    except RuntimeError:
        if user_service(uid, 'show', '-p', 'Result', '--value') != 'start-limit-hit':
            raise
        user_service(uid, 'reset-failed')
        user_service(uid, 'start')
    return wait_for_service_ipc(app, manager, uid)


def cleanup_accounts(retry_uids=None):
    return [account for account in pwd.getpwall()
            if account.pw_uid != 0 and account.pw_dir.startswith('/')
            and (retry_uids is None or account.pw_uid in retry_uids)]


def cleanup_erased_registration(manager, binary, accounts=None, *, authorization=None):
    # Run the verified old CLI from an open descriptor under each owning UID.
    # The transaction root never reads or unlinks a user's home directory.
    if accounts is None:
        accounts = cleanup_accounts()
    pending = set()
    deadline = time.monotonic() + 30
    for index, account in enumerate(accounts):
        runtime = f'/run/user/{account.pw_uid}'
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            report_erase_failure(manager, account.pw_uid)
            pending.update(account.pw_uid for account in accounts[index:])
            break
        try:
            admission = (authorization(account.pw_uid) if authorization is not None
                         else contextlib.nullcontext({}))
            with admission as descriptors:
                result = subprocess.run(
                    [f'/proc/self/fd/{binary}', f'{manager}-erase-user-registration'],
                    user=account.pw_uid, group=account.pw_gid, extra_groups=[],
                    cwd='/', pass_fds=(binary, *descriptors.values()), timeout=remaining,
                    env={'HOME': account.pw_dir, 'PATH': '/usr/bin', 'LC_ALL': 'C',
                         'XDG_RUNTIME_DIR': runtime, 'DBUS_SESSION_BUS_ADDRESS': f'unix:path={runtime}/bus',
                         **{name: str(fd) for name, fd in descriptors.items()}},
                    check=False)
            if result.returncode:
                pending.add(account.pw_uid)
                report_erase_failure(manager, account.pw_uid)
        except (OSError, subprocess.SubprocessError):
            pending.add(account.pw_uid)
            report_erase_failure(manager, account.pw_uid)
    return pending


def report_erase_failure(manager, uid):
    report_user_failure(manager, uid, 'could not remove the user registration after erase')


def report_user_failure(manager, uid, reason):
    try:
        subprocess.run(['/usr/bin/logger', '-t', 'sidravia-' + manager,
                        f'Sidravia UID {uid}: {reason}'],
                       timeout=2, check=False)
    except (OSError, subprocess.SubprocessError):
        pass


def stop_group(scan, gui, timeout):
    entries = scan()
    selected = [(name, fd) for name, fd in entries if (name == 'sidravia_gui') == gui]
    try:
        for _, fd in selected:
            try:
                signal.pidfd_send_signal(fd, signal.SIGTERM)
            except ProcessLookupError:
                pass
        deadline = time.monotonic() + timeout
        while any(alive(fd) for _, fd in selected):
            if time.monotonic() >= deadline:
                raise RuntimeError('application did not exit safely; package files were not replaced')
            time.sleep(.05)
    finally:
        for _, fd in entries:
            os.close(fd)
