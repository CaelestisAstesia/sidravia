"""Add a read-only MSI Type 2 probe to copies of exact validated fixtures."""
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def add_probes(source, output, probe, *, fail=False, keep_old=False):
    shutil.copyfile(source, output)
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        payload = work / "Binary" / "Probe.ibd"
        payload.parent.mkdir()
        shutil.copyfile(probe, payload)
        table = work / "Binary.idt"
        table.write_bytes(b"Name\tData\r\ns72\tV0\r\nBinary\tName\r\nSidraviaCommitProbe\tProbe.ibd\r\n")
        commands = [
            "DELETE FROM InstallExecuteSequence WHERE Action='RemoveUserIntegration'",
            "INSERT INTO CustomAction (Action, Type, Source, Target) VALUES ('ProbePrepare',66,'SidraviaCommitProbe','prepare [ProductCode]')",
            "INSERT INTO CustomAction (Action, Type, Source, Target) VALUES ('ProbeCommit',1602,'SidraviaCommitProbe','commit [ProductCode]')",
            """INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES ('ProbePrepare','Installed AND REMOVE="ALL"',1490)""",
            """INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES ('ProbeCommit','Installed AND REMOVE="ALL"',1501)""",
        ]
        if fail:
            commands += [
                """INSERT INTO CustomAction (Action, Type, Source, Target) VALUES ('ProbeFail',1058,'TARGETDIR','"[SystemFolder]cmd.exe" /d /c exit 91')""",
                """INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES ('ProbeFail','Installed AND REMOVE="ALL"',3990)""",
            ]
        if keep_old:
            commands += ["DELETE FROM InstallExecuteSequence WHERE Action='RemoveExistingProducts'"]
        subprocess.run(["msibuild", output.resolve(), "-i", table,
                        *(argument for sql in commands for argument in ("-q", sql))], cwd=work, check=True)
        action = subprocess.check_output(["msiinfo", "export", output, "CustomAction"], text=True)
        assert "ProbePrepare\t66\tSidraviaCommitProbe\tprepare [ProductCode]" in action
        assert "ProbeCommit\t1602\tSidraviaCommitProbe\tcommit [ProductCode]" in action


fixtures, exe = (Path(arg) for arg in sys.argv[1:])
metadata_path = fixtures / "formal-gate-metadata.json"
metadata = json.loads(metadata_path.read_text())
cases = dict(single=("0.6.0-rc.1", False, False), fault=("0.6.0-rc.1", True, False),
             paired_old=("0.6.0-rc.1", False, False), paired_new=("0.6.0", False, True))
for name, (version, fail, keep_old) in cases.items():
    source, = (fixtures / "good" / version).glob("*.msi")
    assert digest(source) == metadata["inputs"][source.relative_to(fixtures).as_posix()]["sha256"]
    output = fixtures / f"{name}.msi"
    add_probes(source, output, exe, fail=fail, keep_old=keep_old)
    metadata["inputs"][output.name] = {"sha256": digest(output)}
    print(json.dumps({"case": name, "sizeDifference": output.stat().st_size - source.stat().st_size}))
metadata_path.write_text(json.dumps(metadata))
