"""Author and record exact native MSI inputs for committed cleanup testing."""
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

from prepare import CANDIDATE, VERSIONS, author, package, put, table

digest = author.digest


def build_fixtures(source, result, architecture, extensions):
    metadata = dict(source=CANDIDATE, arch=architecture, installDir="Programs/Sidravia",
                    unowned="third-party-note.txt", packages={}, components={}, core=[],
                    fileHashes={}, inputs={})
    result.mkdir()
    for variant, version, output_name in zip(("old", "good"), VERSIONS, ("single", "paired_new"), strict=True):
        path = source / "official" / version / "msi-input"
        name = f"sidravia-v{version}-windows-{architecture}-setup.msi"
        # Full real product authoring and CAB gate before fault-only edits.
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / name
            package(path, output, architecture, extensions, receipt=output.with_suffix(".json"))
            inputs = path / "payload" / "sidravia-files.json"
            inventory = json.loads(inputs.read_bytes())
            files = {row["path"]: row["sha256"] for row in inventory["files"]}
            files[inputs.name] = digest(inputs)
            metadata["fileHashes"][variant] = files
            metadata["components"].update({rel: author.guid(author.uuid.UUID(author.component_id(rel))) for rel in files})
            core = sorted(files.keys() - set(inventory["desktopFiles"]))
            assert not metadata["core"] or metadata["core"] == core
            metadata["core"] = core
            props = {row["Property"]: row["Value"] for row in table(output, "Property")}
            metadata["packages"][variant] = dict(productCode=props["ProductCode"], version=props["ProductVersion"])
            names = {"f" + author.component_id(relative): relative for relative in files}
            versioned = {names[row["File"]]: dict(version=row["Version"], language=row["Language"])
                         for row in table(output, "File") if row["Version"]}
            selected = result / (output_name + ".msi")
            shutil.copyfile(output, selected)

        if variant == "good":
            subprocess.run(["msibuild", selected, "-q",
                            "DELETE FROM InstallExecuteSequence WHERE Action='RemoveExistingProducts'"], check=True)
        metadata["inputs"][selected.name] = dict(
            sha256=digest(selected), productCode=props["ProductCode"], versionedFiles=versioned)
    failed = result / "fault.msi"
    shutil.copyfile(result / "single.msi", failed)
    subprocess.run(["msibuild", failed, "-q",
                    """INSERT INTO CustomAction (Action, Type, Source, Target) VALUES ('ProbeFail',1058,'TARGETDIR','"[SystemFolder]cmd.exe" /d /c exit 91')""",
                    "-q",
                    """INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES ('ProbeFail','Installed AND REMOVE="ALL"',3990)"""],
                   check=True)
    metadata["inputs"][failed.name] = {"sha256": digest(failed)}
    put(result / "formal-gate-metadata.json", metadata)


if __name__ == "__main__":
    source, result, arch, ext = sys.argv[1:]
    build_fixtures(Path(source), Path(result), arch, Path(ext))
