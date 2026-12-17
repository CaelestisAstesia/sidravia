import hashlib
import json
import runpy
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import dev


class InstallerPair(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        source = root / "msi-input"
        (source / "payload").mkdir(parents=True)
        self.inputs = {"target": "windows-amd64", "version": "0.8.0-alpha.1", "productVersion": "0.8.2"}
        (source / "installer.json").write_text(json.dumps(self.inputs))
        (source / "payload/sidravia-files.json").write_bytes(b"{}")
        self.output = root / "pair"
        self.args = dev.parse_args(["msi", "--input", str(source), "--output", str(self.output),
                                    "--toolchain", str(root), "--build-id", "a" * 40])

    def author(self, argv, **kwargs):
        self.assertEqual(Path(argv[argv.index("--input") + 1]), self.args.input)
        package = Path(argv[argv.index("--output") + 1])
        suffix = "system-setup" if "--machine" in argv else "setup"
        self.assertEqual(package.name, f"sidravia-v0.8.0-alpha.1-windows-amd64-{suffix}.msi")
        package.write_bytes(b"msi")
        receipt = Path(argv[argv.index("--receipt") + 1])
        report = dict(self.inputs, name=package.name, buildId=self.args.build_id,
                      filesSha256=hashlib.sha256(b"{}").hexdigest())
        receipt.write_text(json.dumps(report))
        return receipt

    def test_same_input_and_no_overwrite(self):
        with mock.patch.object(dev, "capture", side_effect=[self.args.build_id, ""] * 3), \
             mock.patch.object(dev.subprocess, "run", side_effect=self.author):
            dev.msi_pair(self.args, {})
            self.assertEqual(len(list(self.output.glob("*.msi"))), 2)
            self.assertEqual(len(list(self.output.glob("*.msi.json"))), 2)
            with self.assertRaises(FileExistsError):
                dev.msi_pair(self.args, {})

    def test_reject_different_machine_payload_without_partial_results(self):
        def different(argv, **kwargs):
            receipt = self.author(argv, **kwargs)
            if "--machine" in argv:
                report = json.loads(receipt.read_bytes())
                report["filesSha256"] = "0" * 64
                receipt.write_text(json.dumps(report))
        with mock.patch.object(dev, "capture", side_effect=[self.args.build_id, ""]), \
             mock.patch.object(dev.subprocess, "run", side_effect=different):
            with self.assertRaisesRegex(ValueError, "inconsistent"):
                dev.msi_pair(self.args, {})
            self.assertEqual(list(self.output.iterdir()), [])

    def test_reject_wrong_source(self):
        with mock.patch.object(dev, "capture", return_value="b" * 40):
            with self.assertRaisesRegex(ValueError, "clean checkout"):
                dev.msi_pair(self.args, {})
            self.assertFalse(self.output.exists())

    def test_only_machine_package_embeds_the_validated_checker(self):
        build = runpy.run_path(str(Path(__file__).resolve().parents[3] / "packaging/windows/msi/build.py"))
        source = self.args.input
        checker = source / "msiservicecheck.exe"
        checker.write_bytes(b"checker")
        self.inputs["serviceCheckSha256"] = hashlib.sha256(checker.read_bytes()).hexdigest()
        for machine, trial in ((False, False), (True, True), (True, False)):
            with self.subTest(machine=machine, trial=trial), tempfile.TemporaryDirectory() as tmp:
                work = Path(tmp)
                build["author"](source / "payload", self.inputs, {"Sidravia.exe"}, work,
                                machine=machine, upgrade_trial=trial)
                xml = (work / "package.wxs").read_text()
                self.assertEqual('SourceFile="msiservicecheck.exe"' in xml, machine and not trial)
        checker.write_bytes(b"changed")
        with self.assertRaisesRegex(ValueError, "integrity checker"):
            build["author"](source / "payload", self.inputs, {"Sidravia.exe"}, source.parent, machine=True)
