"""Create disposable publisher-signed test feeds from the real distribution producer."""
import argparse
import csv
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile


REPO = Path(__file__).resolve().parents[3]
CANDIDATE = os.environ.get("MSI_CANDIDATE", "")
VERSIONS = ("0.6.0-rc.1", "0.6.0")
script = REPO / "packaging/windows/msi/build.py"
spec = importlib.util.spec_from_file_location("msi_author", script)
author = importlib.util.module_from_spec(spec)
spec.loader.exec_module(author)


def table(path, name):
    source = subprocess.check_output(["msiinfo", "export", path, name], text=True)
    fields, _, _, *rows = source.splitlines()
    return list(csv.DictReader(io.StringIO("\n".join([fields, *rows])), delimiter="\t"))


def put(path, data):
    path.write_text(json.dumps(data, separators=(",", ":")) + "\n", encoding="utf-8")


def fault(package, scenario, work):
    # This mutates only the fixture after the product authoring and CAB gate.
    if scenario == "old":
        table_path = work / "RegLocator.idt"
        table_path.write_bytes(
            b"Signature_\tRoot\tKey\tName\tType\r\ns72\ti2\ts255\ts255\ti2\r\nRegLocator\tSignature_\r\n"
            b"LateRemovalFixture\t1\tSoftware\\SidraviaMsiGateFixture\tBlockRemoveLate\t2\r\n"
        )
        late_command = '"[SystemFolder]cmd.exe" /d /c exit 91'
        condition = 'SIDRAVIA_MSI_TEST_BLOCK_REMOVE_LATE AND REMOVE="ALL"'
        subprocess.run(["msibuild", package, "-i", table_path, "-q",
                        "INSERT INTO AppSearch (Property, Signature_) VALUES ('SIDRAVIA_MSI_TEST_BLOCK_REMOVE_LATE','LateRemovalFixture')",
                        "-q", "DELETE FROM InstallExecuteSequence WHERE Action='RemoveUserIntegration'",
                        "-q", f"INSERT INTO CustomAction (Action, Type, Source, Target) VALUES ('FixtureLateRemovalFailure',1058,'TARGETDIR','{late_command}')",
                        "-q", f"INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES ('FixtureLateRemovalFailure','{condition}',3990)"],
                       check=True)
    elif scenario == "rollback":
        subprocess.run(["msibuild", package, "-q",
                        "INSERT INTO CustomAction (Action, Type, Target) VALUES ('FixturePrecommitFailure',19,'Intentional MSI fixture failure')",
                        "-q", "INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES ('FixturePrecommitFailure','NOT Installed AND NOT REMOVE',4001)"], check=True)


def package(inputs, output, arch, extensions, *, receipt, build=CANDIDATE):
    assert build and inputs.is_dir()
    subprocess.run([
        "python3", script, "--wixl", shutil.which("wixl"), "--msibuild", shutil.which("msibuild"),
        "--msiinfo", shutil.which("msiinfo"), "--msiextract", shutil.which("msiextract"),
        "--wixl-extensions", extensions, "--input", inputs,
        "--output", output, "--receipt", receipt, "--build-id", build,
    ], check=True)
    summary = subprocess.check_output(["msiinfo", "suminfo", output], text=True)
    template = {"amd64": "x64;1033", "arm64": "Arm64;1033"}[arch]
    if f"Template: {template}" not in summary:
        raise ValueError("incorrect package architecture")


def prepare(source, result, arch, extensions):
    bench = dict(source=CANDIDATE, guiSource=CANDIDATE, arch=arch, installDir="Programs/Sidravia",
                 unowned="third-party-note.txt", packages={}, components={}, core=[], fileHashes={}, inputs={})
    official = result / "official"
    official.mkdir(parents=True)
    with tempfile.TemporaryDirectory(prefix="msi-author-") as temp:
        work = Path(temp)
        private = work / "synthetic.der"
        seed = hashlib.sha256(f"public MSI acceptance fixture {CANDIDATE}".encode()).digest()
        private.write_bytes(bytes.fromhex("302e020100300506032b657004220420") + seed)
        public = subprocess.check_output(["openssl", "pkey", "-in", private, "-inform", "DER", "-pubout", "-outform", "DER"])[-32:]
        assert public.hex() == os.environ["FIXTURE_PUBLIC_KEY"]
        key_id = hashlib.sha256(public).hexdigest()
        for version in VERSIONS:
            first = version == VERSIONS[0]
            name = f"sidravia-v{version}-windows-{arch}-setup.msi"
            package(source / "official" / version / "msi-input", official / name, arch, extensions,
                    receipt=official / (name + ".json"))
            inputs = source / "fixture" / version / "msi-input"
            file_version = json.loads((inputs / "installer.json").read_text(encoding="utf-8"))
            index = inputs / "payload/sidravia-files.json"
            inventory = json.loads(index.read_text(encoding="utf-8"))
            files = {row["path"]: row["sha256"] for row in inventory["files"]}
            files[index.name] = author.digest(index)
            label = "old" if first else "good"
            bench["fileHashes"][label] = files
            bench["components"].update({rel: author.guid(author.uuid.UUID(author.component_id(rel))) for rel in files})
            selected = sorted(files.keys() - set(inventory["desktopFiles"]))
            if bench["core"] and bench["core"] != selected:
                raise ValueError("different Core feature inputs across test releases")
            bench["core"] = selected
            for profile in (("good",) if first else ("good", "rollback")):
                directory = result / profile / version
                directory.mkdir(parents=True)
                file = directory / name
                receipt = directory / (name + ".json")
                package(inputs, file, arch, extensions, receipt=receipt)
                receipt.unlink()
                if first:
                    plain = result / "rollback-control" / name
                    plain.parent.mkdir()
                    shutil.copyfile(file, plain)
                    fault(plain, "old", work)
                    put(plain.with_suffix(".json"), {"sha256": author.digest(plain), "noManagerAction": True})
                else:
                    fault(file, profile, work)
                records = {row["Property"]: row["Value"] for row in table(file, "Property")}
                product = records["ProductCode"]
                technical = records["ProductVersion"]
                if technical != file_version["productVersion"]:
                    raise ValueError("installer technical version changed")
                if profile == "good":
                    bench["packages"][label] = dict(productCode=product, version=technical)
                names = {"f" + author.component_id(relative): relative for relative in files}
                versioned = {names[row["File"]]: dict(version=row["Version"], language=row["Language"])
                             for row in table(file, "File") if row["Version"]}
                digest = author.digest(file)
                bench["inputs"][file.relative_to(result).as_posix()] = dict(
                    sha256=digest, productCode=product, versionedFiles=versioned)
                asset = dict(os="windows", arch=arch, kind="msi", size=file.stat().st_size, name=name,
                             sha256=digest, filesSha256=files[index.name], payloadKind="gui")
                signed = directory / "sidravia-release-msi.json"
                put(signed, dict(schemaVersion=2, keyId=key_id, version=version, buildId=CANDIDATE,
                                 minimumProtocol=1, assets=[asset]))
                subprocess.run(["openssl", "pkeyutl", "-sign", "-rawin", "-keyform", "DER", "-inkey", private,
                                "-in", signed, "-out", directory / "sidravia-release-msi.sig"], check=True)
                url = f"https://github.com/CaelestisAstesia/sidravia/releases/download/v{version}/{name}"
                put(directory / "api.json", [dict(id=1, tag_name="v"+version, prerelease="-" in version, assets=[
                    dict(id=1, name=name, size=file.stat().st_size, state="uploaded",
                         digest="sha256:"+digest, browser_download_url=url)])])
    put(result / "formal-gate-metadata.json", bench)


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("--source", type=Path, required=True)
    ap.add_argument("--result", type=Path, required=True)
    ap.add_argument("--arch", choices=("amd64", "arm64"), required=True)
    ap.add_argument("--extensions", type=Path, required=True)
    args = ap.parse_args()
    prepare(args.source.resolve(), args.result.resolve(), args.arch, args.extensions.resolve())
