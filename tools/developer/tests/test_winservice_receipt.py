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
import winservice_receipt


class ServiceReceipt(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.sha = 'a' * 40
        self.runner = dict(sha=self.sha, runner='github-hosted', os='Windows', arch='X64', admin=True)

    def check_report(self, kind, events, success, sha=None):
        filename, _ = winservice_receipt.PROFILES[kind]
        (self.root / 'runner.json').write_text(json.dumps(self.runner))
        (self.root / filename).write_text('\n'.join(map(json.dumps, events)))
        self.check_input(kind, self.root, success, sha)

    def check_input(self, kind, path, success, sha=None, digest=None):
        extra = [] if digest is None else ['--artifact-digest', digest]
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            code = dev.main(['report', str(path), '--kind', kind, '--format', 'json',
                             '--expected-sha', sha or self.sha, *extra])
        result = json.loads(output.getvalue())
        self.assertEqual(code, 0 if success else 1, result)
        self.assertEqual(result['status'], 'passed' if success else 'failed')
        if success:
            self.assertEqual(result['source']['commit'], sha or self.sha)

            if digest:
                self.assertEqual(result['facts']['artifact_digest'], digest)

    def check_artifact(self, kind):
        filename, _ = winservice_receipt.PROFILES[kind]
        path = self.root / 'receipt.zip'

        def pack(alias=False):
            with zipfile.ZipFile(path, 'w', zipfile.ZIP_DEFLATED) as archive:
                archive.write(self.root / 'runner.json', 'runner.json')
                archive.write(self.root / filename, filename)
                if alias:
                    archive.writestr('Runner.json', '{}')
            return 'sha256:' + hashlib.sha256(path.read_bytes()).hexdigest()

        digest = pack()
        self.check_input(kind, path, True, digest=digest)
        self.check_input(kind, path, False)
        self.check_input(kind, path, False, sha='b' * 40, digest=digest)
        self.check_input(kind, self.root, False, digest=digest)
        self.check_input(kind, path, False, digest=pack(alias=True))
        # Both pieces still pass independently after swapping candidate metadata.
        (self.root / 'runner.json').write_text(json.dumps(dict(self.runner, sha='b' * 40)))
        pack()
        self.check_input(kind, self.root, True, sha='b' * 40)
        self.check_input(kind, path, False, sha='b' * 40, digest=digest)

    def test_required_execution(self):
        for kind, (_, tests) in winservice_receipt.PROFILES.items():
            package = dict(Package='sidravia/internal/background/winservice')
            events = [dict(package, Action='start')]
            for test, messages in tests.items():
                events.append(dict(package, Action='run', Test=test))
                for message in messages:
                    message = message.replace('29000..32000', '30000')
                    events.append(dict(package, Action='output', Test=test,
                                       Output=f'    probe_test.go:12: {message}\n'))
                events.append(dict(package, Action='pass', Test=test))
            events.append(dict(package, Action='pass'))
            with self.subTest(kind=kind):
                if kind == 'windows-gui-pipe':
                    self.assertIn('same_pid_stale_generation_rejected=true',
                                  tests['TestNativeReadOnlyPipeGUI'])
                self.check_report(kind, events, True)
                self.check_artifact(kind)
                self.check_report(kind, events, False, 'b' * 40)
                self.check_report(kind, events, False, 'a' * 8)
                self.check_report(kind, events + events, False)
                self.check_report(kind, events[:-1], False)
                self.check_report(kind, [events[0], events[-1]], False)
                self.runner['admin'] = 1
                self.check_report(kind, events, False)
                self.runner['admin'] = True
                for i, event in enumerate(events):
                    if event['Action'] == 'output':
                        if 'elapsed_ms=' in event['Output']:
                            early = dict(event, Output=event['Output'].replace('30000', '28999'))
                            self.check_report(kind, events[:i] + [early] + events[i+1:], False)
                        self.check_report(kind, events[:i] + events[i+1:], False)
                        self.check_report(kind, events[:i] + [dict(package, Action='output',
                                          Output=event['Output'])] + events[i+1:], False)
                    if event['Action'] == 'pass' and 'Test' in event:
                        self.check_report(kind, events[:i] + [dict(event, Action='skip')] + events[i+1:], False)
