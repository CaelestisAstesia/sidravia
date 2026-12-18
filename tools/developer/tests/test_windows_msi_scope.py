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


class ScopeReceipt(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.sha = 'a' * 40
        rows = []
        for scope in ('user', 'machine'):
            user = scope == 'user'
            for case, local, machine, code in [('clean', False, False, 0), ('same', user, not user, 0 if user else 1603),
                                               ('cross', not user, user, 1603),
                                               ('cross-upgrade', not user, user, 1603)]:
                prop = 'SIDRAVIA_REPLACED_PRODUCTS' if user else 'SIDRAVIA_MACHINE_PRODUCTS'
                rows.append(dict(scope=scope, case=case, user=local, machine=machine, result=code,
                                 property=prop if case in ('same', 'cross-upgrade') else None))
        rows.append(dict(scope='machine', case='registered-only', user=False, machine=False,
                         result=1603, property='SIDRAVIA_MACHINE_PRODUCTS'))
        for visible, code in [('same', 0), ('cross', 1603)]:
            rows.append(dict(scope='machine', case=visible + '-predecessor', user=visible == 'cross',
                             machine=visible == 'same', result=code, property='SIDRAVIA_REPLACED_PRODUCTS'))
        self.report = dict(schema=1, sha=self.sha, actions=rows, sha256=dict(user='1'*64, machine='2'*64))
        package = dict(Package='sidravia/internal/installation/msi')
        parent = dict(package, Test='TestNativePackageScope')
        self.events = [dict(package, Action='start'), dict(parent, Action='run')]
        for name in ('USER', 'MACHINE'):
            test = dict(package, Test=f'TestNativePackageScope/SIDRAVIA_TEST_{name}_MSI')
            self.events.extend([dict(test, Action='run'), dict(test, Action='pass')])
        self.events.extend([dict(parent, Action='pass'), dict(package, Action='pass')])

    def verify(self, success=False, archive=False):
        (self.root / 'scope.json').write_text(json.dumps(self.report))
        (self.root / 'msi-scope.jsonl').write_text('\n'.join(map(json.dumps, self.events)))
        path = self.root
        extra = []
        if archive:
            path = self.root / 'scope.zip'
            with zipfile.ZipFile(path, 'w') as output:
                for name in ('scope.json', 'msi-scope.jsonl'):
                    output.write(self.root / name, name)
            extra = ['--artifact-digest', 'sha256:' + hashlib.sha256(path.read_bytes()).hexdigest()]
        buffer = io.StringIO()
        with contextlib.redirect_stdout(buffer):
            code = dev.main(['report', str(path), '--kind', 'windows-msi-scope', '--format', 'json',
                             '--expected-sha', self.sha, *extra])
        result = json.loads(buffer.getvalue())
        self.assertEqual(code, 0 if success else 1, result)
        self.assertEqual(result['status'], 'passed' if success else 'failed')

    def test_complete(self):
        self.verify(True)
        self.verify(True, archive=True)

    def test_actions(self):
        rows = self.report['actions']
        for row in rows:
            for key in ('user', 'machine', 'result'):
                original = row[key]
                row[key] = 1603 - original if key == 'result' else not original
                self.verify()
                row[key] = original
        rows.pop()
        self.verify()
        rows.append(rows[0])
        self.verify()

    def test_machine_upgrade_properties_are_distinct(self):
        for row in self.report['actions']:
            if row['scope'] == 'machine' and row['property']:
                original = row['property']
                for prop in (None, 'SIDRAVIA_REPLACED_PRODUCTS', 'SIDRAVIA_MACHINE_PRODUCTS'):
                    if prop != original:
                        row['property'] = prop
                        self.verify()
                row['property'] = original

    def test_predecessor_cases_required(self):
        rows = self.report['actions']
        for index in (-1, -2):
            with self.subTest(case=rows[index]['case']):
                old = rows.copy()
                del rows[index]
                self.verify()
                rows[:] = old

    def test_reads(self):
        self.events[3]['Action'] = 'skip'
        self.verify()
        del self.events[2:4]
        self.verify()

    def test_identity(self):
        self.report['sha256']['machine'] = self.report['sha256']['user']
        self.verify()
