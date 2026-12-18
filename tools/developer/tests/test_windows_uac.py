import json
from pathlib import Path
import sys
import unittest

TOOLS = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(TOOLS))
import windows_uac
import windows_vm


class WindowsUAC(unittest.TestCase):
    def test_vm_request(self):
        request = json.loads((TOOLS / 'requests/windows-uac.json').read_text())
        stage, = windows_vm.expand_request(request, {'source': r'C:\src', 'windows_python': r'C:\Portable Python\python.exe'})['stages']
        self.assertEqual(stage['argv'], [r'C:\Portable Python\python.exe', '-B',
                                         r'C:\src\tools\developer\windows_uac.py'])

    def test_context(self):
        for expected, policy, active, changes in [
            ('filtered_admin', 1, True, {}),
            ('elevated_admin', 1, True, dict(elevation_type=2, integrity=12288, admin_group='enabled')),
            ('system', 1, False, dict(sid='S-1-5-18', session=0, elevation_type=1)),
            ('inactive_session', 1, False, {}),
            ('inactive_session', 1, True, dict(session=0)),
            ('uac_disabled', 0, True, {}),
            ('unsplit_token', 1, True, dict(elevation_type=1)),
            ('unexpected_admin_group', 1, True, dict(admin_group='absent_or_disabled')),
            ('unexpected_integrity', 1, True, dict(integrity=4096)),
        ]:
            with self.subTest(expected=expected):
                current = dict(sid='user', elevation_type=3, integrity=8192, session=1, admin_group='deny_only')
                current.update(changes)
                result = windows_uac.classify(current, policy, active)
                self.assertEqual(result['status'], expected)
                self.assertNotIn('sid', result)

    def test_unknown_facts(self):
        for policy, token in [(2, 3), (1, 0)]:
            with self.assertRaises(ValueError):
                windows_uac.classify(dict(elevation_type=token), policy, True)
