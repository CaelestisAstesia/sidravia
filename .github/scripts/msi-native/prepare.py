"""Package candidate-only temporary fixtures from two native Flutter builds."""
from argparse import ArgumentParser
from concurrent.futures import ThreadPoolExecutor
import csv
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import re
import shutil
import struct
import subprocess
import tempfile
from uuid import uuid5
import xml.etree.ElementTree as xml

REPO = Path(__file__).resolve().parents[3]
CANDIDATE = "f67902bf3809a4250c469488aacabcb54f857f42"
GUI_SOURCE = "5919caa9136a774d11d7a24fb88015d03f8450aa"
VERSIONS = {"0.6.0-rc.1": "0.6.1", "0.6.0": "0.6.2"}
FEED = r"C:\Users\Public\SidraviaMSI\fixtures\feed"
ROLES = ("sidraviactl", "sidraviad", "sidraviaupdater", "sidraviamgr")
spec = importlib.util.spec_from_file_location("msi_author", REPO / "packaging/windows/msi/build_prototype.py")
author = importlib.util.module_from_spec(spec)
spec.loader.exec_module(author)


def run(*argv, capture=False, **kwargs):
    return subprocess.run(argv, check=True, capture_output=capture, **kwargs).stdout


def dump(file, value):
    file.write_text(json.dumps(value, separators=(",", ":")), encoding="utf-8")


def digest(file):
    return hashlib.sha256(file.read_bytes()).hexdigest()


def msi_table(file, table):
    raw = run("msiinfo", "export", file, table, capture=True).decode()
    return list(csv.DictReader(io.StringIO(raw), delimiter="\t"))[2:]


def machine(file):
    with file.open("rb") as stream:
        header = stream.read(64)
        if header[:2] != b"MZ":
            raise ValueError(f"{file.name} is not a PE file")
        stream.seek(struct.unpack_from("<I", header, 60)[0])
        signature = stream.read(6)
        if signature[:4] != b"PE\0\0":
            raise ValueError(f"{file.name} has an invalid PE header")
        return struct.unpack_from("<H", signature, 4)[0]


def overlay(work, public):
    trust_path = REPO / "internal/release/trust.go"
    escaped = "".join(f"\\x{value:02x}" for value in public)
    trust, count = re.subn(r'const publisherPublicKey = "[^"]+"',
                          lambda _: f'const publisherPublicKey = "{escaped}"',
                          trust_path.read_text(), count=1)
    if count != 1:
        raise ValueError("publisher trust input changed")
    (work / "trust.go").write_text(trust)
    github_path = REPO / "internal/update/internal/github/github.go"
    overlay_contract = (REPO / "internal/update/internal/testfixture/overlay_windows.go").read_text()
    transport = overlay_contract.split('s + fmt.Sprintf(`', 1)[1].split('`, strconv.Quote(source))', 1)[0]
    github = github_path.read_text().replace('"context"', '"context"\n"os"\n"bytes"\n"path/filepath"', 1)
    (work / "github.go").write_text(github + transport.replace("%s", json.dumps(FEED)))
    target = work / "overlay.json"
    dump(target, {"Replace": {str(trust_path): str(work / "trust.go"), str(github_path): str(work / "github.go")}})
    return target


def payload_files(gui, work, arch, build, overlay_path):
    expected_machine = {"amd64": 0x8664, "arm64": 0xAA64}[arch]
    for version in VERSIONS:
        source = gui / version
        payload = work / f"payload-{version}"
        shutil.copytree(source, payload)
        shutil.copyfile(REPO / "LICENSE", payload / "LICENSE")
        shutil.copytree(REPO / "internal/connection/profile/data", payload / "institution-profiles")
        (payload / "sidravia-msi-poc").touch()

        def build_role(role):
            run("go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", "-overlay", overlay_path,
                "-ldflags", f"-X main.ProductVersion={version} -X main.BuildID={build}",
                "-o", payload / (role + ".exe"), "./cmd/" + role,
                cwd=REPO, env=dict(os.environ, GOOS="windows", GOARCH=arch, CGO_ENABLED="0", GOTOOLCHAIN="local"))

        with ThreadPoolExecutor(3) as pool:
            list(pool.map(build_role, ROLES))
        if not (payload / "Sidravia.exe").is_file() or not (payload / "flutter_windows.dll").is_file():
            raise ValueError("native Flutter payload is incomplete")
        files = []
        pe = {}
        for file in sorted(payload.rglob("*")):
            if file.is_file():
                relative = file.relative_to(payload).as_posix()
                files.append(dict(path=relative, size=file.stat().st_size, sha256=digest(file), mode=420))
                if file.suffix.lower() in (".exe", ".dll"):
                    pe[relative] = machine(file)
        if set(pe.values()) != {expected_machine}:
            raise ValueError(f"unexpected machine values: {pe}")
        index = payload / "sidravia-files.json"
        dump(index, dict(schemaVersion=1, version=version, buildId=build, os="windows", arch=arch,
                         payloadKind="gui", files=files))
        yield version, payload, index, files, pe


def installer(payload, package, arch, technical, work, fail_removal=False):
    if not (work / "payload").exists():
        (work / "payload").symlink_to(payload, target_is_directory=True)
    author.author(payload, technical, work, author.UPGRADE)
    wxs = work / "prototype.wxs"
    tree = xml.parse(wxs)
    target = "x64" if arch == "amd64" else "arm64"
    product = tree.getroot()[0]
    product.set("Id", author.guid(uuid5(author.UPGRADE, target + ":" + technical)))
    if fail_removal:
        add_removal_fault(product)
    tree.write(wxs, encoding="utf-8", xml_declaration=True)
    run("wixl", "-a", target, "-o", package, wxs.name, cwd=work)


def versioned_files(package, file_hashes, expected_runner):
    names = {"f" + uuid5(author.UPGRADE, path.casefold()).hex: path for path in file_hashes}
    entries = {row["File"]: row for row in msi_table(package, "File")}
    hashed = {row["File_"] for row in msi_table(package, "MsiFileHash")}
    if entries.keys() != names.keys():
        raise ValueError("MSI file table differs from the signed payload")
    versioned = {names[identifier]: {
        "version": row["Version"], "language": row["Language"],
    } for identifier, row in entries.items() if row["Version"]}
    if hashed != {identifier for identifier, row in entries.items() if not row["Version"]}:
        raise ValueError("MSI hashes must cover exactly its unversioned files")
    runner = versioned.get("Sidravia.exe")
    if runner != {"version": expected_runner, "language": "1033"}:
        raise ValueError(f"Incorrect MSI version or language for Sidravia.exe: {runner!r}")
    return versioned


def add_removal_fault(product):
    search = author.element(product, "Property", Id="SIDRAVIA_MSI_TEST_BLOCK_REMOVE")
    author.element(search, "RegistrySearch", Id="RemovalFixture", Root="HKCU",
                   Key=r"Software\SidraviaMsiGateFixture", Name="BlockRemove", Type="raw", Win64="no")
    author.element(product, "CustomAction", Id="FixtureRemovalFailure", Error="Intentional MSI fixture failure")
    sequence = product.find(f"{{{author.NAMESPACE}}}InstallExecuteSequence")
    author.element(sequence, "Custom", Action="FixtureRemovalFailure",
                   Sequence="3501").text = 'SIDRAVIA_MSI_TEST_BLOCK_REMOVE AND REMOVE="ALL"'


def check_removal_fault(package):
    searches = {row["Property"]: row["Signature_"] for row in msi_table(package, "AppSearch")}
    locators = {row["Signature_"]: row for row in msi_table(package, "RegLocator")}
    signatures = msi_table(package, "Signature")
    steps = {row["Action"]: row for row in msi_table(package, "InstallExecuteSequence")}
    actions = {row["Action"]: row for row in msi_table(package, "CustomAction")}
    fault = steps["FixtureRemovalFailure"]
    locator = locators[searches["SIDRAVIA_MSI_TEST_BLOCK_REMOVE"]]
    if (signatures or locator["Root"] != "1" or locator["Type"] != "2" or
            locator["Key"] != r"Software\SidraviaMsiGateFixture" or locator["Name"] != "BlockRemove" or
            fault["Condition"] != 'SIDRAVIA_MSI_TEST_BLOCK_REMOVE AND REMOVE="ALL"' or
            not int(steps["AppSearch"]["Sequence"]) < int(steps["RemoveFiles"]["Sequence"]) <
                int(fault["Sequence"]) < int(steps["InstallFinalize"]["Sequence"]) or
            actions["FixtureRemovalFailure"]["Type"] != "19" or actions["SetInstallLocation"]["Type"] != "51"):
        raise ValueError("incomplete MSI predecessor fault authoring")


def add_precommit_fault(package):
    run("msibuild", package, "-q",
        "INSERT INTO `CustomAction` (`Action`,`Type`,`Target`) "
        "VALUES ('FixturePrecommitFailure',19,'Intentional MSI fixture failure')",
        "-q", "INSERT INTO `InstallExecuteSequence` (`Action`,`Condition`,`Sequence`) "
        "VALUES ('FixturePrecommitFailure','NOT Installed AND NOT REMOVE',4001)")


def prepare(gui, out, arch):
    if (gui / "source-commit.txt").read_text().strip() != GUI_SOURCE:
        raise ValueError("Flutter product source does not match the candidate")
    out.mkdir()
    metadata = dict(source=CANDIDATE, guiSource=GUI_SOURCE, arch=arch, installDir="Programs/Sidravia-MSI-PoC",
                    unowned="third-party-note.txt", packages={}, components={}, core=[], fileHashes={}, inputs={})
    old_versioned = {}
    with tempfile.TemporaryDirectory(prefix="msi-authoring-") as temporary:
        work = Path(temporary)
        key = work / "publisher.pem"
        run("openssl", "genpkey", "-algorithm", "Ed25519", "-out", key)
        public = run("openssl", "pkey", "-in", key, "-pubout", "-outform", "DER", capture=True)[-32:]
        key_id = hashlib.sha256(public).hexdigest()
        overlay_path = overlay(work, public)
        for version, payload, index, files, pe in payload_files(gui, work, arch, CANDIDATE, overlay_path):
            old = version == "0.6.0-rc.1"
            label = "old" if old else "good"
            file_hashes = {file["path"]: file["sha256"] for file in files}
            file_hashes["sidravia-files.json"] = digest(index)
            metadata["fileHashes"][label] = file_hashes
            for profile in ("good",) if old else ("good", "rollback"):
                directory = out / profile / version
                directory.mkdir(parents=True)
                file = directory / f"sidravia-v{version}-windows-{arch}-gui-msi.msi"
                staging = Path(tempfile.mkdtemp(dir=work))
                installer(payload, file, arch, VERSIONS[version], staging, fail_removal=old)
                if old:
                    check_removal_fault(file)
                if profile == "rollback":
                    add_precommit_fault(file)
                actions = {entry["Action"]: entry for entry in msi_table(file, "CustomAction")}
                location = actions.get("SetInstallLocation", {})
                if location.get("Type") != "51" or location.get("Source") != "ARPINSTALLLOCATION" or location.get("Target") != "[INSTALLFOLDER]":
                    raise ValueError("MSI lost its installed location registration action")
                summary = run("msiinfo", "suminfo", file, capture=True).decode()
                template = ("x64" if arch == "amd64" else "Arm64") + ";1033"
                if f"Template: {template}" not in summary:
                    raise ValueError("MSI package architecture is incorrect")
                fields = {row["Property"]: row["Value"] for row in msi_table(file, "Property")}
                if fields["UpgradeCode"] != author.guid(author.UPGRADE) or fields["ProductVersion"] != VERSIONS[version]:
                    raise ValueError("MSI database identity mismatch")
                versioned = versioned_files(file, file_hashes, "0.6.0.1" if old else "0.6.0.2")
                if old:
                    old_versioned = versioned
                else:
                    for path, record in old_versioned.items():
                        if path not in file_hashes or metadata["fileHashes"]["old"][path] == file_hashes[path]:
                            continue
                        next_version = tuple(map(int, versioned[path]["version"].split("."))) if path in versioned else ()
                        if next_version <= tuple(map(int, record["version"].split("."))):
                            raise ValueError(f"Changed Windows file did not advance its resource version: {path}")
                asset = dict(os="windows", arch=arch, kind="gui-msi", name=file.name, size=file.stat().st_size,
                             sha256=digest(file), filesSha256=digest(index), payloadKind="gui")
                relative = file.relative_to(out).as_posix()
                metadata["inputs"][relative] = dict(sha256=asset["sha256"], architecture=template, pe=pe,
                                                    productCode=fields["ProductCode"], versionedFiles=versioned)
                if profile == "good":
                    metadata["packages"][label] = dict(productCode=fields["ProductCode"], version=VERSIONS[version])
                    for rel in file_hashes:
                        metadata["components"][rel] = author.guid(uuid5(author.UPGRADE, rel.casefold()))
                    core = {row["Component_"] for row in msi_table(file, "FeatureComponents") if row["Feature_"] == "Core"}
                    selected = sorted(rel for rel in file_hashes if "c" + uuid5(author.UPGRADE, rel.casefold()).hex in core)
                    if metadata["core"] and metadata["core"] != selected:
                        raise ValueError("Core component selection changed between versions")
                    metadata["core"] = selected
                signed = directory / "sidravia-release-msi.json"
                dump(signed, dict(schemaVersion=2, keyId=key_id, version=version, buildId=CANDIDATE,
                                  minimumProtocol=1, assets=[asset]))
                run("openssl", "pkeyutl", "-sign", "-rawin", "-inkey", key, "-in", signed,
                    "-out", directory / "sidravia-release-msi.sig")
                url = f"https://github.com/CaelestisAstesia/sidravia/releases/download/v{version}/{file.name}"
                dump(directory / "api.json", [dict(id=1, tag_name="v"+version, prerelease="-" in version, assets=[
                    dict(id=1, name=file.name, size=file.stat().st_size, state="uploaded",
                         digest="sha256:"+asset["sha256"], browser_download_url=url)])])
                print(arch, version, profile, asset["sha256"], flush=True)
    dump(out / "formal-gate-metadata.json", metadata)


def main():
    parser = ArgumentParser()
    parser.add_argument("--gui", required=True, type=Path)
    parser.add_argument("--out", required=True, type=Path)
    parser.add_argument("--arch", required=True, choices=("amd64", "arm64"))
    args = parser.parse_args()
    prepare(args.gui.resolve(), args.out.resolve(), args.arch)


if __name__ == "__main__":
    main()
