"""Offline checks only. Never supply hosted runner credentials or install a package."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import unittest


TOOLS = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(TOOLS))
import windows_service_layout


class ServiceProof(unittest.TestCase):
    def test_machine_layout_execution(self):
        package = "sidravia/internal/installation/layout"
        parent = 'TestInstalledMSIScope'
        machine = parent + '/SIDRAVIA_TEST_MACHINE_MSI_DIR'

        def event(action, test=None):
            data = dict(Package=package, Action=action)
            if test:
                data['Test'] = test
            return (json.dumps(data) + '\n').encode()

        start = event('start') + event('run', parent)
        end = event('pass', parent) + event('pass')
        windows_service_layout.verify(start + event('run', machine) + event('pass', machine) + end)
        for body in (b'', event('run', machine) + event('skip', machine),
                     event('run', machine) + event('fail', machine),
                     event('run', parent + '/other') + event('pass', parent + '/other')):
            with self.assertRaises(ValueError):
                windows_service_layout.verify(start + body + end)

    @unittest.skipUnless(shutil.which('pwsh'), 'requires PowerShell Core')
    def test_reject_non_hosted_and_custom_hooks(self):
        env = dict(os.environ, GITHUB_ACTIONS='false', RUNNER_ENVIRONMENT='self-hosted')
        for args in ([], ['-Observe'], ['-Hook', 'other.ps1']):
            with self.subTest(args=args):
                run = subprocess.run(['pwsh', '-NoProfile', '-NonInteractive', '-File',
                                      str(TOOLS / 'windows_service_proof.ps1'), *args],
                                     env=env, capture_output=True, timeout=15)
                self.assertNotEqual(run.returncode, 0)
                if '-Hook' in args:
                    self.assertIn(b'Hook', run.stderr)
                else:
                    self.assertIn(b'Disposable hosted Windows x86_64 or ARM64 runner required', run.stderr)
