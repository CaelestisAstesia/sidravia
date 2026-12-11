from pathlib import Path
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import windows_arm64_smoke as smoke
from verify_distribution import VerificationError


def windows_error(code):
    error = PermissionError(13, f'Win32 {code}')
    error.winerror = code
    return error


class RuntimeReadiness(unittest.TestCase):
    def test_only_identified_windows_contention_is_retried(self):
        record = {'pid': 10}
        retries = {}
        with (mock.patch.object(smoke, 'read_runtime_bytes', side_effect=[
            FileNotFoundError(), windows_error(32), windows_error(33), b'{"pid": 10}',
        ]) as read, mock.patch.object(smoke.time, 'sleep') as sleep):
            self.assertEqual(smoke.wait_runtime(Path('runtime.json'), None, retries=retries), record)
        self.assertEqual(read.call_count, 4)
        self.assertEqual(sleep.call_count, 3)
        self.assertEqual(retries, {'32': 1, '33': 1})

    def test_access_denied_and_unclassified_permission_error_fail_immediately(self):
        for error in (windows_error(5), PermissionError(13, 'no native code')):
            with self.subTest(error=error), mock.patch.object(smoke, 'read_runtime_bytes', side_effect=error) as read:
                with self.assertRaises(PermissionError) as caught:
                    smoke.wait_runtime(Path('runtime.json'), None)
                self.assertIs(caught.exception, error)
                read.assert_called_once()

    def test_persistent_sharing_has_a_bounded_wait_and_preserves_last_native_code(self):
        path = Path('runtime.json')
        retries = {}
        with (mock.patch.object(smoke, 'read_runtime_bytes', side_effect=windows_error(32)) as read,
              mock.patch.object(smoke.time, 'sleep')):
            with self.assertRaisesRegex(RuntimeError, 'daemon runtime record did not appear') as caught:
                smoke.wait_runtime(path, None, retries=retries)
        self.assertEqual(read.call_count, 120)
        self.assertEqual(retries, {'32': 120})
        self.assertEqual(caught.exception.__cause__.winerror, 32)


class SmokeCleanup(unittest.TestCase):
    def setUp(self):
        fixture = tempfile.TemporaryDirectory()
        self.addCleanup(fixture.cleanup)
        self.root = Path(fixture.name)
        self.report = {'label': 'portable-gui', 'layout': 'portable'}
        self.processes = mock.Mock()
        self.gui = mock.Mock(pid=12)
        self.gui.poll.return_value = None

    def test_startup_access_denial_survives_a_distinct_cleanup_failure(self):
        denied = windows_error(5)
        self.gui.wait.side_effect = RuntimeError('owner exit unconfirmed')
        with (mock.patch.object(smoke.subprocess, 'Popen', return_value=self.gui),
              mock.patch.object(smoke, 'wait_runtime', side_effect=denied)):
            with self.assertRaises(PermissionError) as caught:
                smoke.smoke_runtime(self.processes, self.root, self.root, self.report, 'version', 'build', gui=True)
        self.assertIs(caught.exception, denied)
        self.assertEqual(self.report['startup'], {'status': 'failed', 'error': str(denied), 'winerror': 5})
        self.assertEqual(self.report['cleanup']['status'], 'failed')
        self.assertIn('owner exit unconfirmed', self.report['cleanup']['error'])
        self.processes.wait_for_exit.assert_not_called()

    def test_missing_runtime_record_does_not_confirm_unobserved_daemon_exit(self):
        with (mock.patch.object(smoke.subprocess, 'Popen', return_value=self.gui),
              mock.patch.object(smoke, 'wait_runtime', side_effect=RuntimeError('startup stopped'))):
            with self.assertRaisesRegex(RuntimeError, 'startup stopped'):
                smoke.smoke_runtime(self.processes, self.root, self.root, self.report, 'version', 'build', gui=True)
        self.assertEqual(self.report['cleanup'], {'status': 'unconfirmed', 'guiExited': True,
                                                   'runtimeRecordAbsent': True})
        self.processes.wait_for_exit.assert_not_called()

    def test_late_removal_after_startup_failure_does_not_confirm_daemon_exit(self):
        with (mock.patch.object(smoke.subprocess, 'Popen', return_value=self.gui),
              mock.patch.object(smoke, 'wait_runtime', side_effect=RuntimeError('startup stopped')),
              mock.patch.object(smoke, 'path_absent', side_effect=[False, False, True]) as absent,
              mock.patch.object(smoke.time, 'sleep') as sleep):
            with self.assertRaisesRegex(RuntimeError, 'startup stopped'):
                smoke.smoke_runtime(self.processes, self.root, self.root, self.report, 'version', 'build', gui=True)
        self.assertEqual(absent.call_count, 3)
        self.assertEqual(sleep.call_count, 2)
        self.assertEqual(self.report['cleanup'], {'status': 'unconfirmed', 'guiExited': True,
                                                   'runtimeRecordAbsent': True})
        self.processes.wait_for_exit.assert_not_called()

    def test_real_ctl_check_still_requires_record_removal_after_owner_and_daemon_exit(self):
        @smoke.contextlib.contextmanager
        def daemon_handle(pid, *, synchronized):
            self.assertEqual(pid, 20)
            self.assertTrue(synchronized)
            yield 'verified-handle'

        def publish(path, child, *, retries):
            path.touch()
            return {'buildId': 'build', 'productVersion': 'version', 'pid': 20}

        def status(executable, arguments, log, **options):
            self.assertEqual(arguments, ['daemon', 'status'])
            log.write_text('(running) version build desktop', encoding='utf-8')
            return 0

        self.processes.process_handle.side_effect = daemon_handle
        with (mock.patch.object(smoke.subprocess, 'Popen', return_value=self.gui),
              mock.patch.object(smoke, 'wait_runtime', side_effect=publish),
              mock.patch.object(smoke, 'invoke', side_effect=status)):
            with self.assertRaisesRegex(VerificationError, 'daemon_runtime_record_remains'):
                smoke.smoke_runtime(self.processes, self.root, self.root, self.report, 'version', 'build', gui=True)
        self.assertEqual(self.report['startup']['status'], 'passed')
        self.assertEqual(self.report['ipc'], {'buildId': 'build', 'version': 'version', 'mode': 'desktop'})
        self.assertEqual(self.report['cleanup']['status'], 'failed')
        self.assertTrue(self.report['cleanup']['guiExited'])
        self.assertTrue(self.report['cleanup']['daemonExited'])
        self.assertFalse(self.report['cleanup']['runtimeRecordAbsent'])
        self.processes.wait_for_exit.assert_called_once_with('verified-handle')


if __name__ == '__main__':
    unittest.main()
