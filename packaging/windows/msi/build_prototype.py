"""Build the locally tested per-user MSI prototype using Fedora wixl."""

from argparse import ArgumentParser
from pathlib import Path
import re
import subprocess
import tempfile
import uuid
import xml.etree.ElementTree as ET


UPGRADE = uuid.UUID("54eba942-659c-4599-b4c0-5099f2df81e6")
ARCHITECTURES = {"amd64": "x64", "arm64": "arm64"}
NAMESPACE = "http://schemas.microsoft.com/wix/2006/wi"
ET.register_namespace("", NAMESPACE)


def guid(value):
    return "{" + str(value).upper() + "}"


def element(parent, tag, **attributes):
    name = f"{{{NAMESPACE}}}{tag}"
    return ET.Element(name, attributes) if parent is None else ET.SubElement(parent, name, attributes)


def author(payload, version, work, upgrade_code, target="x64"):
    root = element(None, "Wix")
    product = element(root, "Product", Name="Sidravia MSI Prototype", Manufacturer="Sidravia",
                      Id=guid(uuid.uuid5(upgrade_code, f"{target}:{version}")), UpgradeCode=guid(upgrade_code),
                      Version=version, Language="1033")
    element(product, "Package", Id="*", InstallerVersion="500", Compressed="yes", InstallScope="perUser")
    element(product, "Media", Id="1", Cabinet="payload.cab", EmbedCab="yes")

    upgrade = element(product, "Upgrade", Id=guid(upgrade_code))
    element(upgrade, "UpgradeVersion", Minimum="0.0.0", IncludeMinimum="yes", Maximum=version,
            IncludeMaximum="no", MigrateFeatures="yes", Property="SIDRAVIA_REPLACED_PRODUCTS")
    element(upgrade, "UpgradeVersion", Minimum=version, IncludeMinimum="yes", OnlyDetect="yes",
            Property="SIDRAVIA_NEWER_PRODUCTS")
    element(product, "Condition", Message="A later Sidravia version is already installed.").text = "Installed OR NOT SIDRAVIA_NEWER_PRODUCTS"
    sequence = element(product, "InstallExecuteSequence")
    element(product, "CustomAction", Id="SetInstallLocation", Property="ARPINSTALLLOCATION", Value="[INSTALLFOLDER]")
    element(sequence, "Custom", Action="SetInstallLocation", After="CostFinalize")
    element(sequence, "RemoveExistingProducts", After="InstallFinalize")

    target = element(product, "Directory", Id="TARGETDIR", Name="SourceDir")
    user = element(target, "Directory", Id="LocalAppDataFolder")
    programs = element(user, "Directory", Id="UserPrograms", Name="Programs")
    install = element(programs, "Directory", Id="INSTALLFOLDER", Name="Sidravia-MSI-PoC")
    core = element(product, "Feature", Id="Core", Title="Sidravia Core", Level="1")
    desktop = element(product, "Feature", Id="Desktop", Title="Sidravia Desktop", Level="1")
    core_files = {"sidraviad.exe", "sidraviactl.exe", "sidraviamgr.exe", "sidraviaupdater.exe",
                  "sidravia-msi-poc", "sidravia-files.json", "LICENSE", "BUILD-INFO.txt", "THIRD-PARTY-NOTICES.txt"}

    directories = {Path("."): install}
    for path in sorted(payload.rglob("*")):
        relative = path.relative_to(payload)
        stable_id = uuid.uuid5(upgrade_code, relative.as_posix().casefold()).hex
        parent = directories[relative.parent]
        if path.is_symlink():
            raise ValueError(f"symbolic link in payload: {relative}")
        if path.is_dir():
            directories[relative] = element(parent, "Directory", Id="d" + stable_id, Name=path.name)
        elif path.is_file():
            component = element(parent, "Component", Id="c" + stable_id,
                                Guid=guid(uuid.UUID(stable_id)), Win64="yes")
            element(component, "File", Id="f" + stable_id, Name=path.name,
                    Source=str(Path("payload", relative)))
            element(component, "RegistryValue", Root="HKCU", Key="Software\\SidraviaMSIPrototype\\Files",
                    Name=stable_id, Type="string", Value="1", KeyPath="yes")
            feature = core if relative.parts[0] == "institution-profiles" or relative.as_posix() in core_files else desktop
            element(feature, "ComponentRef", Id="c" + stable_id)
    tree = ET.ElementTree(root)
    tree.write(work / "prototype.wxs", encoding="utf-8", xml_declaration=True)


def main():
    parser = ArgumentParser(description=__doc__)
    parser.add_argument("--wixl", type=Path, required=True)
    parser.add_argument("--payload", type=Path, required=True, help="validated bundle for the selected architecture")
    parser.add_argument("--version", required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--arch", choices=ARCHITECTURES, default="amd64")
    parser.add_argument("--upgrade-code", type=uuid.UUID, default=UPGRADE)
    args = parser.parse_args()
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", args.version):
        parser.error("the MSI prototype requires an explicit three-field Installer version")
    payload, output = args.payload.resolve(), args.output.absolute()
    if not (payload / "sidravia-msi-poc").is_file() or output.exists() or output.is_symlink():
        parser.error("requires a dedicated MSI payload and a new output path")
    target = ARCHITECTURES[args.arch]
    with tempfile.TemporaryDirectory(dir=output.parent) as tmp:
        work = Path(tmp)
        (work / "payload").symlink_to(payload, target_is_directory=True)
        try:
            author(payload, args.version, work, args.upgrade_code, target)
        except (OSError, ValueError) as error:
            parser.error(str(error))
        package = work / "candidate.msi"
        subprocess.run([args.wixl.resolve(), "-a", target, "-o", package, "prototype.wxs"],
                       cwd=work, check=True)
        output.hardlink_to(package)


if __name__ == "__main__":
    main()
