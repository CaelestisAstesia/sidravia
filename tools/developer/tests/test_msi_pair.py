import hashlib
import json
import runpy
import sys
import tempfile
import unittest
import xml.etree.ElementTree as ET
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
import dev


class InstallerPair(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name).resolve()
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
        self.assertEqual(package.name, f"sidravia-v0.8.0-alpha.1-{self.args.target}-{suffix}.msi")
        package.write_bytes(b"msi")
        receipt = Path(argv[argv.index("--receipt") + 1])
        report = dict(self.inputs, name=package.name, buildId=self.args.build_id, schemaVersion=1,
                      size=3, sha256=hashlib.sha256(b"msi").hexdigest(),
                      filesSha256=hashlib.sha256(b"{}").hexdigest())
        receipt.write_text(json.dumps(report))
        return receipt

    def test_same_input_and_no_overwrite(self):
        with mock.patch.object(dev, "capture", side_effect=[self.args.build_id, ""] * 3), \
             mock.patch.object(dev.subprocess, "run", side_effect=self.author):
            dev.author_msi(self.args, {})
            self.assertEqual(len(list(self.output.glob("*.msi"))), 2)
            self.assertEqual(len(list(self.output.glob("*.msi.json"))), 2)
            with self.assertRaises(FileExistsError):
                dev.author_msi(self.args, {})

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
                dev.author_msi(self.args, {})
            self.assertEqual(list(self.output.iterdir()), [])

    def test_arm64_authors_both_scopes(self):
        self.args.target = self.inputs["target"] = "windows-arm64"
        (self.args.input / "installer.json").write_text(json.dumps(self.inputs))
        with mock.patch.object(dev, "capture", side_effect=[self.args.build_id, ""] * 2), \
             mock.patch.object(dev.subprocess, "run", side_effect=self.author) as run:
            dev.author_msi(self.args, {})
        self.assertEqual(["--machine" in call.args[0] for call in run.call_args_list], [False, True])
        self.assertEqual(len(list(self.output.iterdir())), 4)

    def test_matrix_identity_must_match_before_authoring(self):
        for target, version in [("windows-arm64", self.inputs["version"]), ("windows-amd64", "0.8.1")]:
            self.args.target, self.args.version = target, version
            with mock.patch.object(dev, "capture", side_effect=[self.args.build_id, ""]), \
                 mock.patch.object(dev.subprocess, "run") as run:
                with self.assertRaisesRegex(ValueError, "expected"):
                    dev.author_msi(self.args, {})
                run.assert_not_called()
                self.assertFalse(self.output.exists())

    def test_changed_machine_bytes_do_not_expose_user_package(self):
        def changed(argv, **kwargs):
            self.author(argv, **kwargs)
            if "--machine" in argv:
                Path(argv[argv.index("--output") + 1]).write_bytes(b"bad")
        with mock.patch.object(dev, "capture", side_effect=[self.args.build_id, ""]), \
             mock.patch.object(dev.subprocess, "run", side_effect=changed):
            with self.assertRaisesRegex(ValueError, "inconsistent"):
                dev.author_msi(self.args, {})
            self.assertEqual(list(self.output.iterdir()), [])

    def test_reject_wrong_source(self):
        with mock.patch.object(dev, "capture", return_value="b" * 40):
            with self.assertRaisesRegex(ValueError, "clean checkout"):
                dev.author_msi(self.args, {})
            self.assertFalse(self.output.exists())

    def test_only_machine_package_embeds_the_validated_checker(self):
        build = runpy.run_path(str(Path(__file__).resolve().parents[3] / "packaging/windows/msi/build.py"))
        source = self.args.input
        helper = source / "msiintegration.exe"
        helper.write_bytes(b"integration")
        self.inputs["integrationSha256"] = hashlib.sha256(helper.read_bytes()).hexdigest()
        checker = source / "msiservicecheck.exe"
        checker.write_bytes(b"checker")
        self.inputs["serviceCheckSha256"] = hashlib.sha256(checker.read_bytes()).hexdigest()
        for arch, machine, expected in (
                ("amd64", False, "{DA5EFA36-1E7E-5C64-8F95-1A8D912E3124}"),
                ("amd64", True, "{56BF3C83-39AC-5F9C-AD0F-AE94151AA347}"),
                ("arm64", False, "{77B99680-D0FA-58D0-88A0-507110149891}"),
                ("arm64", True, "{DFB47790-CD2C-5852-B807-576A0BA12A9A}")):
            self.inputs["target"] = "windows-" + arch
            with self.subTest(arch=arch, machine=machine), tempfile.TemporaryDirectory() as tmp:
                work = Path(tmp)
                build["author"](source / "payload", self.inputs, {"Sidravia.exe"}, work,
                                machine=machine)
                xml = (work / "package.wxs").read_text()
                self.assertIn('SourceFile="msiintegration.exe"', xml)
                self.assertEqual('SourceFile="msiservicecheck.exe"' in xml, machine)
                ns = {"w": build["NAMESPACE"]}
                product = ET.fromstring(xml).find("w:Product", ns)
                self.assertEqual(product.get("Id"), expected)
                conditions = {node.text for node in product.findall("w:Condition", ns)}
                own, other = "SIDRAVIAEXISTINGFILES", "SIDRAVIAEXISTINGMACHINEFILES"
                if machine:
                    own, other = other, own
                self.assertIn(f"Installed OR NOT {other}", conditions)
                self.assertIn(f"Installed OR SIDRAVIA_REPLACED_PRODUCTS OR NOT {own}", conditions)
        checker.write_bytes(b"changed")
        with self.assertRaisesRegex(ValueError, "integrity checker"):
            build["author"](source / "payload", self.inputs, {"Sidravia.exe"}, source.parent, machine=True)
