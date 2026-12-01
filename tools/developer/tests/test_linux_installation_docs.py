import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from linux_installation_docs import bundled_installation_guide


class BundledInstallationGuideTests(unittest.TestCase):
    def test_offline_guide_preserves_local_steps_and_pins_other_pages(self):
        root = Path(__file__).resolve().parents[3]
        commit = 'f' * 40
        guide = bundled_installation_guide(root, commit)
        self.assertIn('sudo dnf install', guide)
        self.assertIn('./sidravia_gui', guide)
        self.assertIn('](#撤销系统集成)', guide)
        self.assertIn(f'/blob/{commit}/docs/guide.md#第一次连接', guide)
        self.assertIn(f'/blob/{commit}/docs/cli.md)', guide)
