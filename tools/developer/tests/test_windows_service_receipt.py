import contextlib
import hashlib
import io
import json
from pathlib import Path
import sys
import tempfile
import unittest
import zipfile

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import dev
import windows_service_receipt as service


SETUP_MESSAGES = (
    'elevated_manager_grant_checked=true unrelated_sid_rejected=true',
    'elevated_profile_start=true elevated_pipe_identity=true',
    'installed_profiles=true invalid_profile_request_rejected=true protected_catalog_empty=true daemon_stop_denied=true',
    'elevated_manager_revoke_checked=true unrelated_user_denied=true uninstall_guard_checked=true',
)


def events(package, names):
    base = dict(Package='sidravia/internal/' + package)
    rows = [dict(base, Action='start')]
    for name in names:
        test = dict(base, Test=name)
        rows.append(dict(test, Action='run'))
        if name == 'TestInstalledSetup':
            for message in SETUP_MESSAGES:
                rows.append(dict(test, Action='output', Output=f'    setup.go:12: {message}\n'))
        if name == 'TestInstalledPipe':
            for message in ('operator_registered=true wrong_product_rejected=true replacement_rejected=true '
                            'admin_self_confirmed=true filtered_token=true manager_grant=true',
                            'ordinary_start=true pid=7136', 'other_user_denied=true',
                            'ordinary_dial=true daemon_status=true pid=7136 mode=windows_service',
                            'ordinary_ctl=true ordinary_aot=true pid=7136',
                            'ordinary_stop=true publication_removed=true',
                            'provisioned_removal_rejected=true transaction_recovery=true',
                            'verified_control=true config_write_denied=true ctl_lifecycle=true manager_lifecycle=true',
                            'unauthorized_control_denied=true',
                            'gui_control=true gui_initial_pid=8100 gui_final_pid=9100 '
                            'gui_stop_confirmed=true gui_service_survived=true',
                            'stale_publication_recovered=true regrant_revoked=true',
                            'live_revoke_rejected=true operator_revoked=true former_control_denied=true manager_revoke=true'):
                rows.append(dict(test, Action='output', Output=f'    probe.go:42: {message}\n'))
        rows.append(dict(test, Action='pass'))
    rows.append(dict(base, Action='pass'))
    return '\n'.join(map(json.dumps, rows))


class ServiceReceipt(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.sha = 'a' * 40
        self.machine = 'b' * 64
        self.meta = dict(schema=1, sha=self.sha, runner='github-hosted', os='Windows', arch='X64',
                         admin=True, applicationDefault=True, applicationRestored=True, registered=True, observed=True, cleanup=True,
                         machine_sha256=self.machine)
        self.operator_tests = (
            'TestInstalledControllerInput', 'TestGrantTransactionInterruption', 'TestOperatorControlPermissions',
            'TestOperatorGrantRequiresConfirmation', 'TestOperatorRevocationAfterCrash')
        self.files = {
            'operator.jsonl': events('background/winservice', self.operator_tests),
            'ownership.jsonl': events('installation/msi', service.OWNERSHIP),
            'layout.jsonl': events('installation/layout', ['TestInstalledMSIScope',
                'TestInstalledMSIScope/SIDRAVIA_TEST_MACHINE_MSI_DIR']),
            'probe.jsonl': events('background/winservice', service.PROBE),
        }

    def test_require_application_mode_before_and_after(self):
        for key in ('applicationDefault', 'applicationRestored'):
            with self.subTest(key=key):
                self.meta[key] = False
                self.check()
                self.meta[key] = True

    def write_receipt(self, archive=False):
        path = self.root
        self.files['service.json'] = json.dumps(self.meta)
        for name, data in self.files.items():
            (path / name).write_text(data)
        digest = None
        if archive:
            path = self.root / 'receipt.zip'
            with zipfile.ZipFile(path, 'w') as output:
                for name, data in self.files.items():
                    output.writestr(name, data)
            digest = 'sha256:' + hashlib.sha256(path.read_bytes()).hexdigest()
        return path, digest

    def check(self, success=False, archive=False, author=True):
        path, digest = self.write_receipt(archive)
        extra = ['--expected-machine-sha256', self.machine] if author else []
        if digest:
            extra += ['--artifact-digest', digest]
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            code = dev.main(['report', str(path), '--kind', 'windows-service', '--expected-sha',
                             self.sha, '--format', 'json', *extra])
        result = json.loads(output.getvalue())
        self.assertEqual(code, 0 if success else 1, result)
        if success:
            self.assertEqual(result['facts']['operator_tests'], sorted(self.operator_tests))
            self.assertEqual(result['facts']['ordinary_start_pid'], 7136)
            self.assertEqual(result['facts']['client_pid'], 7136)
            self.assertEqual(result['facts']['cleanup'], 'passed')
            for key in ('admin_self_confirmed', 'filtered_token', 'manager_grant', 'manager_revoke',
                        'provisioned_removal_rejected', 'transaction_recovery',
                        'gui_control', 'gui_stop_confirmed', 'gui_service_survived',
                        'verified_control', 'config_write_denied', 'ctl_lifecycle',
                        'manager_lifecycle', 'unauthorized_control_denied'):
                self.assertIs(result['facts'][key], True)

        return result

    def test_startup_checks_are_distinct(self):
        original = self.files['ownership.jsonl']
        for case in ('automatic_allowed', 'disabled'):
            with self.subTest(case=case):
                self.files['ownership.jsonl'] = original.replace('/' + case, '/automatic')
                self.check(False)

    def test_service_architecture(self):
        for arch in ('X64', 'ARM64'):
            self.meta['arch'] = arch
            self.assertEqual(self.check(True)['facts']['architecture'], arch)
        self.meta['arch'] = 'X86'
        self.check(False)

    def test_gui_pids(self):
        original = self.files['probe.jsonl']
        for final in (9100, 8100):
            self.files['probe.jsonl'] = original.replace('gui_final_pid=9100', f'gui_final_pid={final}')
            facts = self.check(True)['facts']
            self.assertEqual((facts['gui_initial_pid'], facts['gui_final_pid']), (8100, final))
        for field in ('gui_initial_pid=8100', 'gui_final_pid=9100'):
            key = field.split('=')[0]
            for replacement in ('', f'{key}=0', f'{key}=-1', f'{key}=1.2', f'{key}=4294967296', f'{field} {field}'):
                with self.subTest(field=field, replacement=replacement):
                    self.files['probe.jsonl'] = original.replace(field, replacement)
                    self.check()

    def test_identity_and_completion(self):
        self.check(True)
        self.check(True, archive=True)
        self.check(author=False)
        for key in self.meta:
            original = self.meta[key]
            self.meta[key] = {'sha': 'c'*40, 'machine_sha256': 'd'*64}.get(key, False)
            self.check()
            self.meta[key] = original

    def test_execution(self):
        for name in list(self.files):
            original = self.files[name]
            for change in ('skip', 'fail'):
                self.files[name] = original.replace('"pass"', json.dumps(change), 1)
                self.check()
            self.files[name] = original
        del self.files['probe.jsonl']
        self.check(archive=True)

    def test_operator_evidence(self):
        del self.files['operator.jsonl']
        self.check()
        self.check(archive=True)
        for missing in self.operator_tests:
            with self.subTest(missing=missing):
                self.files['operator.jsonl'] = events('background/winservice',
                                                      [t for t in self.operator_tests if t != missing])
                self.check()
        self.files['operator.jsonl'] = self.files['probe.jsonl']
        self.check(archive=True)

    def test_probe(self):
        original = self.files['probe.jsonl']
        for field in ('ordinary_start', 'other_user_denied', 'ordinary_dial',
                      'daemon_status', 'ordinary_ctl', 'ordinary_aot', 'ordinary_stop', 'publication_removed',
                      'windows_service', 'pid=7136', 'operator_changes_runtime'):
            self.files['probe.jsonl'] = original.replace(field, 'missing', 1)
            self.check()
        self.files['probe.jsonl'] = original.replace('pid=7136', 'pid=7137', 1)
        self.check()

    def test_client_evidence(self):
        rows = self.files['probe.jsonl'].splitlines()
        index = next(i for i, row in enumerate(rows) if 'ordinary_ctl=' in row)
        clients = rows.pop(index)
        for position, row in ((index, ''), (index, clients.replace('7136', '7137')),
                              (index - 1, clients), (index + 1, clients)):
            with self.subTest(position=position, row=row):
                self.files['probe.jsonl'] = '\n'.join(rows[:position] + ([row] if row else []) + rows[position:])
                self.check()

    def test_registration_and_revocation(self):
        original = self.files['probe.jsonl']
        for field in ('operator_registered', 'wrong_product_rejected', 'replacement_rejected',
                      'admin_self_confirmed', 'filtered_token', 'manager_grant', 'manager_revoke',
                      'verified_control', 'config_write_denied', 'ctl_lifecycle',
                      'manager_lifecycle', 'unauthorized_control_denied',
                      'provisioned_removal_rejected', 'transaction_recovery',
                      'gui_control', 'gui_stop_confirmed', 'gui_service_survived',
                      'stale_publication_recovered', 'regrant_revoked',
                      'live_revoke_rejected', 'operator_revoked', 'former_control_denied'):
            for change in ('', field + '=false'):
                with self.subTest(field=field, change=change):
                    self.files['probe.jsonl'] = original.replace(field + '=true', change)
                    self.check()
        for field, offset in (('operator_registered', 1), ('verified_control', -1), ('verified_control', 1),
                              ('provisioned_removal_rejected', -1), ('gui_control', 1),
                              ('unauthorized_control_denied', 1), ('operator_revoked', -1)):
            rows = original.splitlines()
            i = next(i for i, row in enumerate(rows) if field in row)
            event = rows.pop(i)
            self.files['probe.jsonl'] = '\n'.join(rows)
            self.check()
            rows.insert(i + offset, event)
            self.files['probe.jsonl'] = '\n'.join(rows)
            self.check()

    def test_setup_only(self):
        self.meta['setupOnly'] = True
        # A full probe cannot override the explicit setup-only metadata.
        self.check()
        self.files['probe.jsonl'] = events('background/winservice', service.SETUP_PROBE)
        for archive in (False, True):
            path, digest = self.write_receipt(archive)
            result = service.inspect_setup(path, self.sha, self.machine, digest)
            self.assertEqual(result['report_kind'], 'windows-service-setup')
            facts = result['facts']
            self.assertIs(facts['filtered_token_verified'], False)
            self.assertNotIn('ordinary_start_pid', facts)
            for token in ' '.join(SETUP_MESSAGES).split():
                self.assertIs(facts[token.split('=')[0]], True)
            with self.assertRaises(ValueError):
                service.inspect(path, self.sha, self.machine, digest)
            with self.assertRaises(ValueError):
                service.inspect_setup(path, self.sha, 'c' * 64, digest)
        del self.meta['setupOnly']
        self.check()
        self.write_receipt()
        with self.assertRaises(ValueError):
            service.inspect_setup(self.root, self.sha, self.machine)
        for invalid in (False, 1, 'true', None):
            self.meta['setupOnly'] = invalid
            self.write_receipt()
            with self.assertRaises(ValueError):
                service.inspect_setup(self.root, self.sha, self.machine)

    def test_setup_requires_ordered_evidence(self):
        self.meta['setupOnly'] = True
        original = events('background/winservice', service.SETUP_PROBE)
        invalid = [self.files['probe.jsonl'], original.replace('TestInstalledSetup', 'TestInstalledPipe'),
                   original.replace('operator_changes_runtime', 'other_case'),
                   original.replace('protected_catalog_empty=true daemon_stop_denied=true', 'private_catalog_denied=true'),
                   original.replace('"pass"', '"skip"', 1)]
        for message in SETUP_MESSAGES:
            invalid.append(original.replace(message, ''))
            for token in message.split():
                invalid.append(original.replace(token, token.replace('true', 'false')))
        for first, second in zip(SETUP_MESSAGES, SETUP_MESSAGES[1:]):
            invalid.append(original.replace(first, 'SWAP').replace(second, first).replace('SWAP', second))
        for index, bad in enumerate(invalid):
            with self.subTest(case=index):
                self.files['probe.jsonl'] = bad
                self.write_receipt()
                with self.assertRaises(ValueError):
                    service.inspect_setup(self.root, self.sha, self.machine)
