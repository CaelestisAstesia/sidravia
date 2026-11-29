import ast
import contextlib
import os
from pathlib import Path
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
from types import ModuleType, SimpleNamespace
import unittest
from unittest import mock

if sys.platform == 'linux':
    import fcntl

ROOT = Path(__file__).resolve().parents[3]
LINUX = ROOT / 'packaging/linux'
COMMON = LINUX / 'maintenance.py'
RPM_CALLBACKS = LINUX / 'rpm_maintenance.py'
DEBIAN_CALLBACKS = LINUX / 'debian/maintenance.py'
sys.path.insert(0, str(ROOT / 'tools/developer'))
from debian_packaging import maintainer_scripts
from linux_rpm import maintenance_scripts


def load(callbacks=RPM_CALLBACKS):
    module = ModuleType('package_maintenance')
    for source in (COMMON, callbacks):
        exec(compile(source.read_bytes(), str(source), 'exec'), vars(module))
    return module


class EmbeddedScriptContracts(unittest.TestCase):
    def test_package_scripts_embed_shared_operations_and_only_their_own_callbacks(self):
        rpm_scripts = maintenance_scripts(ROOT)
        deb_scripts = maintainer_scripts(ROOT, 'sidravia', {})
        for manager, scripts in (('rpm', rpm_scripts), ('deb', deb_scripts)):
            for name, text in scripts.items():
                with self.subTest(manager=manager, script=name):
                    if manager == 'deb':
                        _, start, body = text.partition("<<'SIDRAVIA_PYTHON'\n")
                        self.assertTrue(start and body.endswith('SIDRAVIA_PYTHON\n'))
                        text = body.removesuffix('SIDRAVIA_PYTHON\n')
                    tree = ast.parse(text)
                    functions = {node.name for node in tree.body if isinstance(node, ast.FunctionDef)}
                    self.assertIn('process_targets', functions)
                    self.assertIn('start_and_probe_user_service', functions)
                    self.assertEqual('wait_for_transaction_exit' in functions, manager == 'rpm')
                    self.assertEqual('complete_deb' in functions, manager == 'deb')
                    self.assertIsInstance(tree.body[-1], ast.Raise)


@unittest.skipUnless(sys.platform == 'linux' and hasattr(os, 'pidfd_open'), 'requires Linux pidfds')
class MaintenanceContracts(unittest.TestCase):
    def test_cleanup_child_inherits_only_explicit_maintenance_descriptors(self):
        m = load()
        account = SimpleNamespace(pw_uid=1000, pw_gid=1000, pw_dir='/home/fixture')
        with mock.patch.object(m.pwd, 'getpwall', return_value=[account]), \
                mock.patch.object(m.subprocess, 'run', return_value=SimpleNamespace(returncode=0)) as child:
            self.assertEqual(m.cleanup_erased_registration('rpm', 10), set())
            args, options = child.call_args
            self.assertEqual(args[0], ['/proc/self/fd/10', 'rpm-erase-user-registration'])
            self.assertEqual(options['pass_fds'], (10,))
            self.assertNotIn('SIDRAVIA_DEB_ERASE_AUTH_FD', options['env'])

            authorization = mock.Mock(return_value=contextlib.nullcontext({'SIDRAVIA_DEB_ERASE_AUTH_FD': 11}))
            self.assertEqual(m.cleanup_erased_registration('deb', 10, [account], authorization=authorization), set())
            authorization.assert_called_once_with(account.pw_uid)
            args, options = child.call_args
            self.assertEqual(args[0], ['/proc/self/fd/10', 'deb-erase-user-registration'])
            self.assertEqual(options['pass_fds'], (10, 11))
            self.assertEqual(options['user'], account.pw_uid)
            self.assertEqual(options['env']['SIDRAVIA_DEB_ERASE_AUTH_FD'], '11')

    def test_debian_erase_authorization_is_one_packet_for_one_pending_uid(self):
        m = load(DEBIAN_CALLBACKS)
        m.DEB_PACKAGE = 'sidravia-core'
        state = {'package': m.DEB_PACKAGE, 'action': 'remove', 'phase': 'quiesced', 'cleanupUIDs': [1000, 1001]}
        with mock.patch.object(m, 'trusted', return_value=SimpleNamespace(st_mode=0o100600)), \
                mock.patch.object(m, 'load_state', return_value=state):
            with m.authorize_erase(1000, state) as descriptors:
                self.assertEqual(set(descriptors), {'SIDRAVIA_DEB_ERASE_AUTH_FD'})
                fd = descriptors['SIDRAVIA_DEB_ERASE_AUTH_FD']
                with socket.socket(fileno=os.dup(fd)) as peer:
                    peer.settimeout(1)
                    self.assertEqual(peer.type, socket.SOCK_SEQPACKET)
                    self.assertEqual(peer.recv(256), b'sidravia-deb-erase-v1\0sidravia-core\0' + b'1000\0')
                    self.assertEqual(peer.recv(256), b'')
            with self.assertRaisesRegex(RuntimeError, 'lacks an active Debian authorization'):
                with m.authorize_erase(1002, state):
                    self.fail('non-pending account received a socket')

    def test_core_payload_allows_missing_gui_only_with_exact_marker(self):
        m = load()
        with tempfile.TemporaryDirectory() as tmp:
            app = Path(tmp)
            (app / 'sidravia.rpm').write_text('sidravia-rpm-v1\n')
            for name in ('sidraviad', 'sidraviactl'):
                (app / name).write_bytes(b'fixture')
            marker = app / 'sidravia.rpm-core'
            with mock.patch.object(m, 'APP', app), mock.patch.object(Path, 'iterdir', return_value=[]):
                with self.assertRaises(FileNotFoundError):
                    m.targets()
                marker.write_text('sidravia-rpm-core-v1\n')
                self.assertEqual(m.targets(), [])
                marker.write_text('invalid\n')
                with self.assertRaises(FileNotFoundError):
                    m.targets()
                marker.write_text('sidravia-rpm-core-v1\n')
                (app / 'sidraviad').unlink()
                with self.assertRaises(FileNotFoundError):
                    m.targets()

    def test_process_inventory_accepts_old_and_new_payloads_but_requires_core(self):
        m = load()
        with tempfile.TemporaryDirectory() as tmp:
            app = Path(tmp)
            (app / 'sidravia.rpm').write_text('sidravia-rpm-v1\n')
            for name in ('sidravia_gui', 'sidraviad', 'sidraviactl'):
                (app / name).write_bytes(b'fixture')
            with mock.patch.object(m, 'APP', app), mock.patch.object(Path, 'iterdir', return_value=[]):
                self.assertEqual(m.targets(), [])
                (app / 'sidraviaupdater').write_bytes(b'old updater')
                self.assertEqual(m.targets(), [])
                (app / 'sidraviad').unlink()
                with self.assertRaises(FileNotFoundError):
                    m.targets()

    def test_inventory_still_finds_running_legacy_updater(self):
        m = load()
        with tempfile.TemporaryDirectory() as tmp:
            app = Path(tmp)
            (app / 'sidravia.rpm').write_text('sidravia-rpm-v1\n')
            for name in ('sidravia_gui', 'sidraviad', 'sidraviactl'):
                (app / name).write_bytes(b'fixture')
            shutil.copy2(shutil.which('sleep'), app / 'sidraviaupdater')
            process = subprocess.Popen([str(app / 'sidraviaupdater'), '30'])
            try:
                with mock.patch.object(m, 'APP', app), mock.patch.object(Path, 'iterdir', return_value=[Path('/proc') / str(process.pid)]):
                    entries = m.targets()
                try:
                    self.assertEqual([name for name, _ in entries], ['sidraviaupdater'])
                    self.assertTrue(m.alive(entries[0][1]))
                finally:
                    for _, fd in entries:
                        os.close(fd)
            finally:
                process.terminate()
                process.wait(timeout=3)

    def test_deleted_legacy_updater_still_blocks_replacement(self):
        m=load()
        with tempfile.TemporaryDirectory() as tmp:
            app=Path(tmp);(app/'sidravia.rpm').write_text('sidravia-rpm-v1\n')
            for name in ('sidravia_gui','sidraviad','sidraviactl'):
                (app/name).write_bytes(b'fixture')
            updater=app/'sidraviaupdater';shutil.copy2(shutil.which('sleep'),updater)
            process=subprocess.Popen([str(updater),'30'])
            try:
                updater.unlink()
                with mock.patch.object(m,'APP',app),mock.patch.object(Path,'iterdir',return_value=[Path('/proc')/str(process.pid)]):
                    with self.assertRaisesRegex(RuntimeError,'older executable generation'):
                        m.targets()
            finally:
                process.terminate();process.wait(timeout=3)

    def test_guard_setup_failure_cannot_acknowledge_success(self):
        m = load()
        with tempfile.TemporaryDirectory(prefix='rpm-guard-failure-') as tmp:
            path = Path(tmp) / 'gate'
            lock = os.open(path, os.O_CREAT | os.O_RDONLY, 0o644)
            parent = os.pidfd_open(os.getpid())
            transaction = os.open(Path(tmp) / 'transaction', os.O_CREAT | os.O_RDWR, 0o644)
            try:
                fcntl.flock(lock, fcntl.LOCK_EX)
                with mock.patch.object(m.os, 'setsid', side_effect=OSError('synthetic setup failure')):
                    with self.assertRaisesRegex(RuntimeError, 'did not become ready'):
                        m.hold_until_transaction_exits(lock, parent, transaction)
            finally:
                for fd in (lock, parent, transaction): os.close(fd)
            with path.open() as check:
                fcntl.flock(check, fcntl.LOCK_EX | fcntl.LOCK_NB)

    def test_exact_installation_signals_only_its_process(self):
        if os.geteuid() != 0:
            namespace = ['unshare', '--user', '--map-root-user', '--pid', '--fork', '--mount-proc']
            probe = subprocess.run(namespace + ['true'], env=dict(os.environ, LC_ALL='C'),
                                   capture_output=True, text=True, timeout=10)
            if probe.returncode and probe.stderr.startswith('unshare:') and 'Operation not permitted' in probe.stderr:
                self.skipTest('host forbids unprivileged user/PID namespace creation')
            self.assertEqual(probe.returncode, 0, probe.stdout + probe.stderr)
            child = subprocess.run(['unshare', '--user', '--map-root-user', '--pid', '--fork', '--mount-proc',
                sys.executable, '-m', 'unittest', 'test_rpm_maintenance.MaintenanceContracts.test_exact_installation_signals_only_its_process'],
                cwd=Path(__file__).parent, env=dict(os.environ, LC_ALL='C'),
                capture_output=True, text=True, timeout=10)
            self.assertEqual(child.returncode, 0, child.stdout + child.stderr)
            return
        m = load()
        with tempfile.TemporaryDirectory(prefix='rpm-maintenance-') as tmp:
            app = Path(tmp) / 'app'
            app.mkdir()
            (app / 'sidravia.rpm').write_text('sidravia-rpm-v1\n')
            for name in m.NAMES:
                shutil.copy2('/usr/bin/sleep', app / name)
            runtime = app / 'gui-runtime'
            runtime.mkdir()
            shutil.copy2('/usr/bin/sleep', runtime / 'sidravia_gui')
            other = Path(tmp) / 'other'
            other.mkdir()
            shutil.copy2('/usr/bin/sleep', other / 'sidraviad')
            own = subprocess.Popen([str(app / 'sidraviad'), '60'])
            bystander = subprocess.Popen([str(other / 'sidraviad'), '60'])
            gui = subprocess.Popen([str(runtime / 'sidravia_gui'), '60'])
            try:
                m.APP = app
                with self.assertRaisesRegex(RuntimeError, 'legacy installation'):
                    m.require_cooperative_installation()
                self.assertIsNone(own.poll())
                (app / 'sidravia.rpm-lifecycle').write_text('sidravia-rpm-lifecycle-v1\n')
                m.require_cooperative_installation()
                m.stop_group(m.targets, False, 2)
                self.assertEqual(own.wait(timeout=2), -signal.SIGTERM)
                self.assertIsNone(gui.poll())
                m.stop_group(m.targets, True, 2)
                self.assertEqual(gui.wait(timeout=2), -signal.SIGTERM)
                self.assertIsNone(bystander.poll())
            finally:
                for process in (own, bystander, gui):
                    if process.poll() is None: process.terminate()
                    process.wait(timeout=3)

    def test_guard_releases_when_transaction_unlocks_while_host_stays_alive(self):
        with tempfile.TemporaryDirectory(prefix='rpm-guard-') as tmp:
            gate = Path(tmp) / 'lock'
            code = f'''import os,fcntl,sys
sys.path.insert(0, {str(Path(__file__).resolve().parent)!r})
from test_rpm_maintenance import load
m=load()
fd=os.open({str(gate)!r},os.O_CREAT|os.O_RDONLY,0o644);fcntl.flock(fd,fcntl.LOCK_EX)
tx=os.open({str(gate)+'.transaction'!r},os.O_CREAT|os.O_RDWR,0o644);fcntl.lockf(tx,fcntl.LOCK_EX)
parent=os.pidfd_open(os.getpid());m.hold_until_transaction_exits(fd,parent,tx);os.close(fd)
print('ready',flush=True);sys.stdin.readline();fcntl.lockf(tx,fcntl.LOCK_UN)
print('unlocked',flush=True);sys.stdin.readline()
'''
            supervisor = subprocess.Popen([sys.executable, '-c', code], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
            try:
                self.assertEqual(supervisor.stdout.readline().strip(), 'ready')
                with gate.open() as lock:
                    with self.assertRaises(BlockingIOError): fcntl.flock(lock, fcntl.LOCK_SH | fcntl.LOCK_NB)
                    supervisor.stdin.write('\n');supervisor.stdin.flush()
                    self.assertEqual(supervisor.stdout.readline().strip(),'unlocked')
                    deadline = time.monotonic() + 3
                    while True:
                        try:
                            fcntl.flock(lock, fcntl.LOCK_SH | fcntl.LOCK_NB)
                            break
                        except BlockingIOError:
                            if time.monotonic() >= deadline: self.fail('orphaned maintenance gate')
                            time.sleep(.02)
                    self.assertIsNone(supervisor.poll())
                    supervisor.communicate('\n', timeout=5)
            finally:
                if supervisor.poll() is None: supervisor.kill()
                supervisor.wait(timeout=3)
