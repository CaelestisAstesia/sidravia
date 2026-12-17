"""Author a Sidravia MSI (per-user by default) from a validated native Windows distribution."""

from argparse import ArgumentParser
import hashlib
import json
from pathlib import Path
import re
import struct
import subprocess
import tempfile
import uuid
import xml.etree.ElementTree as ET


UPGRADE = uuid.UUID("54eba942-659c-4599-b4c0-5099f2df81e6")
MACHINE_UPGRADE = uuid.uuid5(UPGRADE, "perMachine")
SERVICE_EXE = "sidraviad.exe"
SERVICE_NAME = "Sidravia"
USER_CONDITION = "NOT ALLUSERS AND NOT MSIINSTALLPERUSER"
MACHINE_CONDITION = 'ALLUSERS = "1" AND NOT MSIINSTALLPERUSER'
TRIAL_CONDITION = MACHINE_CONDITION + ' AND UILevel = 2'
ARCHITECTURES = {"amd64": "x64", "arm64": "arm64"}
INSTALL_DIRECTORY = "SidraviaFolder"
GENERATION_KEY = r"Software\Sidravia\Installer\Products"
FILES_KEY = r"Software\Sidravia\Installer\Files"
GENERATION_PROPERTY = "SIDRAVIAINSTALLGENERATION"
NAMESPACE = "http://schemas.microsoft.com/wix/2006/wi"
SERVICE_CHECK_MANAGER = "SidraviaServiceCheckManager"
INTEGRITY_EXE = "msiservicecheck.exe"
INTEGRITY_BINARY = "SidraviaServiceIntegrity"
INTEGRITY_ACTION = "CheckServiceIntegrity"
# Reinstalling the shared service component resets an operator's automatic
# start selection to demand. Upgrades already require the exact stopped service.
CREATE_SERVICE = "VersionNT AND NOT Installed AND NOT SIDRAVIA_REPLACED_PRODUCTS"
INTEGRITY_CONDITION = "(NOT Installed AND SIDRAVIA_REPLACED_PRODUCTS) OR (Installed AND UPGRADINGPRODUCTCODE)"
# Embedded EXE, deferred, NoImpersonate. Synchronous with exit status checked.
INTEGRITY_TYPE = 2 | 1024 | 2048
# Immediate, synchronous Type 2 actions use the invoking token and check exit
# status before the transaction. Never elevate the manager.
SERVICE_CHECKS = (
    ("CheckServiceInstall", "NOT Installed", 1451, "check-service-install"),
    ("CheckServiceRemoval", "Installed AND NOT UPGRADINGPRODUCTCODE", 1452, "check-service-remove"),
    ("CheckServiceReplacement", "Installed AND UPGRADINGPRODUCTCODE", 1453, "check-service-replace"),
)
TRIAL_A = "{E624FA0B-CB26-5112-83BD-2279B570F3F2}"
TRIAL_B = "{12074DE4-B8D3-55F5-AD9E-5FF4E2881EA0}"
TRIAL_GATE = ('(Installed AND REMOVE="ALL") OR (NOT Installed AND NOT SIDRAVIA_NEWER_PRODUCTS '
              f'AND SIDRAVIA_REPLACED_PRODUCTS = "{TRIAL_A}")')
TRIAL_CHECKS = tuple(
    (action, condition, position, command.replace("check-service-", "check-trial-"))
    for action, condition, position, command in SERVICE_CHECKS
)
CORE_CHANGE = '(Installed AND (REMOVE <> "ALL" OR &Core <> 2)) OR (NOT Installed AND &Core <> 3)'
REJECT_SERVICE_CHANGE = (
    'RollbackDisabled OR PATCH OR REINSTALL OR (UPGRADINGPRODUCTCODE AND NOT Installed) OR ' + CORE_CHANGE
)
REJECT_TRIAL_CHANGE = (
    'RollbackDisabled OR PATCH OR REINSTALL OR &Desktop>2 OR &Desktop=1 OR '
    f'(UPGRADINGPRODUCTCODE AND (NOT Installed OR ProductCode<>"{TRIAL_A}")) OR ' + CORE_CHANGE
)
UNINSTALL_MANAGER = "SidraviaUninstallManager"
UNINSTALL_ACTION = "RemoveUserIntegration"
UNINSTALL_COMMAND = "msi uninstall-integration [ProductCode]"
UNINSTALL_CONDITION = ('Installed AND REMOVE="ALL" AND NOT UPGRADINGPRODUCTCODE '
                       'AND NOT SIDRAVIAPRESERVEUSERINTEGRATION')
# Type 2 (embedded EXE), Continue, Commit, InScript. Without NoImpersonate
# the standard per-user transaction runs it as the current user.
UNINSTALL_ACTION_TYPE = 2 | 64 | 512 | 1024
UNINSTALL_ACTION_SEQUENCE = 1501
CLEANUP_ACTION = "RemoveUserData"
CLEANUP_COMMAND = 'msi cleanup-data [ProductCode] "[SIDRAVIACLEANUPREQUEST]"'
CLEANUP_AUTHORIZE = "AuthorizeUserDataCleanup"
CLEANUP_AUTHORIZE_COMMAND = 'msi authorize-cleanup [ProductCode] "[SIDRAVIACLEANUPREQUEST]"'
CLEANUP_AUTHORIZE_TYPE = 2 | 64 | 1024
CLEANUP_STAMP = "StampCleanupRequest"
CLEANUP_STAMP_VALUE = "[CLIENTPROCESSID] [Date] [Time]"
CLEANUP_STAMP_SEQUENCE = 752
CLEANUP_AUTHORIZE_SEQUENCE = 1502
CLEANUP_CONDITION = (UNINSTALL_CONDITION + ' AND UILevel >= 5'
                     ' AND SIDRAVIACLEANUPACCEPTED="1" AND NOT RollbackDisabled AND SIDRAVIACLEANUPREQUEST')
CLEANUP_ACTION_SEQUENCE = 1503

FIRST_INSTALL = "NOT Installed AND NOT SIDRAVIA_REPLACED_PRODUCTS"
FIRST_INSTALL_UI = f"UILevel >= 5 AND {FIRST_INSTALL} AND NOT Preselected"
INTEGRATION_ACTIONS = (
    ("EnableUserPath", "path enable", 'SIDRAVIAUSERPATH = "1"'),
    ("EnableGUIAutostart", "autostart set gui", 'SIDRAVIAAUTOSTART = "1" AND &Desktop = 3'),
    ("EnableCoreAutostart", "autostart set daemon", 'SIDRAVIAAUTOSTART = "1" AND &Desktop <> 3'),
)
SECURE_INSTALL_OPTIONS = (
    "SIDRAVIADESKTOPSHORTCUT", "SIDRAVIANOSTARTMENU", "SIDRAVIAAUTOSTART", "SIDRAVIAUSERPATH",
)
REPOSITORY = Path(__file__).resolve().parents[3]
LICENSE_TEXT = REPOSITORY / "LICENSE"
INSTALLER_ICON = REPOSITORY / "gui/windows/runner/resources/app_icon.ico"
AUTHORING = Path(__file__).resolve().parent
WIZARD_FRAGMENTS = ("install_choice.wxs", "uninstall.wxs")
LOCALIZED_UI_START = 700

ET.register_namespace("", NAMESPACE)


def guid(value):
    return "{" + str(value).upper() + "}"


def element(parent, tag, **attributes):
    name = f"{{{NAMESPACE}}}{tag}"
    return ET.Element(name, attributes) if parent is None else ET.SubElement(parent, name, attributes)


def component_id(relative, namespace=UPGRADE):
    return uuid.uuid5(namespace, relative.casefold()).hex


def license_rtf():
    lines = LICENSE_TEXT.read_text(encoding="ascii").splitlines()
    escaped = (line.replace("\\", "\\\\").replace("{", "\\{").replace("}", "\\}") for line in lines)
    return r"{\rtf1\ansi\deff0{\fonttbl{\f0 Segoe UI;}}\fs18 " + r"\par ".join(escaped) + "}"


def brand_rule_bitmap():
    # A single navy pixel expanded by the native MSI bitmap control.
    pixel = bytes((64, 43, 23, 0))
    return (struct.pack("<2sIHHI", b"BM", 54 + len(pixel), 0, 0, 54)
            + struct.pack("<IiiHHIIiiII", 40, 1, 1, 1, 24, 0, len(pixel), 0, 0, 0, 0)
            + pixel)


def machine_dialogs(fragment):
    # Share the license, feature selection, navigation and completion UI.
    # Per-user actions must never run from a system installation.
    for dialog in fragment.iter(f"{{{NAMESPACE}}}Dialog"):
        name = dialog.get("Id")
        if name != "SidraviaUninstall":
            dialog.set("Title", "[ProductName] System Setup")
        for control in list(dialog):
            key = control.get("Id")
            if key in {"Autostart", "Path", "Launch", "IntegrationHelp", "UninstalledHeading",
                       "CleanupDescription", "Cleanup", "Scope"}:
                dialog.remove(control)
            elif key == "AccountOptions":
                control.set("Text", r"{\SidraviaSection}System service (administrator required)")
            elif key == "ShortcutOptions":
                control.set("Text", r"{\SidraviaSection}Shortcuts for all users")
            elif key == "Description" and name == "SidraviaSetupComplete":
                control.set("Height", "98")
                control.set("Text", "To manage the service, authorize your local administrator account in Settings or run .\\sidraviamanager.exe service operator grant --interactive in the installation folder.")
            elif key == "Description" and name == "SidraviaUninstall":
                control.set("Height", "85")
                control.set("Text", "Remove Sidravia for all users. Stop the service and revoke its authorization before removal. Local data is kept.")
            elif key in {"Finish", "Remove"}:
                for publish in list(control):
                    if publish.get("Event") != "EndDialog":
                        control.remove(publish)
        if name == "SidraviaIntegration":
            element(dialog, "Control", Id="ServiceHelp", Type="Text", X="22", Y="78",
                    Width="346", Height="43",
                    Text="Install for all users. Stop the service before upgrading. Before uninstalling, also revoke service authorization.")
    for show in fragment.iter(f"{{{NAMESPACE}}}Show"):
        if show.get("Dialog") == "SidraviaSetupComplete":
            show.set("Condition", "SidraviaFirstInstallAccepted")


def author_localized_ui(product, ui_sequence, work, *, machine=False):
    translations = json.loads((AUTHORING / "zh-CN.json").read_text(encoding="utf-8"))
    if machine:
        machine_labels = json.loads((AUTHORING / "machine.zh-CN.json").read_text(encoding="utf-8"))
        translations.update(machine_labels)
    used = set()
    labels = {}
    first_sequence = LOCALIZED_UI_START + len(ui_sequence.findall(f"{{{NAMESPACE}}}Custom"))

    def translated(text):
        style = ""
        if text.startswith("{\\"):
            stop = text.index("}") + 1
            style, text = text[:stop], text[stop:]
        chinese = translations.get(text)
        if chinese is None:
            return style + text
        used.add(text)
        # Keep dynamic Installer properties in the control. Property
        # expansion is not recursive. Split at fields and translate the
        # surrounding text independently for both languages.
        fields = re.split(r"(\[[A-Za-z][A-Za-z0-9]*\])", text)
        localized = re.split(r"(\[[A-Za-z][A-Za-z0-9]*\])", chinese)
        if fields[1::2] != localized[1::2]:
            raise ValueError(f"Installer text fields changed in translation: {text}")
        rendered = []
        for index, (english, chinese) in enumerate(zip(fields, localized, strict=True)):
            if english == chinese or index % 2:
                rendered.append(english)
                continue
            pair = (english, chinese)
            if pair not in labels:
                sequence = first_sequence + len(labels)
                if sequence >= 748:
                    raise ValueError("localized installer actions must precede the wizard")
                name = f"SidraviaUILabel{sequence}"
                if english:
                    element(product, "Property", Id=name, Value=english)
                element(product, "CustomAction", Id=f"Translate{name}", Property=name, Value=chinese)
                element(ui_sequence, "Custom", Action=f"Translate{name}", Sequence=str(sequence)).text = (
                    "UserLanguageID = 2052"
                )
                labels[pair] = name
            rendered.append(f"[{labels[pair]}]")
        return style + "".join(rendered)

    for filename in WIZARD_FRAGMENTS:
        fragment = ET.parse(AUTHORING / filename)
        if machine:
            machine_dialogs(fragment)
        for node in fragment.iter():
            for attribute in ("Title", "Text"):
                if attribute in node.attrib:
                    node.set(attribute, translated(node.attrib[attribute]))
        fragment.write(work / filename, encoding="utf-8", xml_declaration=True)
    required = machine_labels.keys() if machine else translations.keys()
    if required - used:
        raise ValueError(f"unused installer translations: {required - used}")


def author_choice_defaults(product, ui_sequence):
    for offset, (action, choice, condition) in enumerate((
            ("DefaultDesktopChoice", "SidraviaInstallGUI", "NOT SIDRAVIACOREONLY"),
            ("DefaultStartMenuChoice", "SidraviaCreateStartMenu", 'SIDRAVIANOSTARTMENU <> "1"'))):
        element(product, "CustomAction", Id=action, Property=choice, Value="1")
        element(ui_sequence, "Custom", Action=action, Sequence=str(748 + offset)).text = (
            f"{FIRST_INSTALL_UI} AND {condition}"
        )


def author_user_actions(product, sequence, ui_sequence):
    element(product, "CustomAction", Id="LaunchSidravia", FileKey="f" + component_id("Sidravia.exe"),
            ExeCommand="", Return="asyncNoWait")
    previous = "RemoveExistingProducts"
    for action, command, condition in INTEGRATION_ACTIONS:
        element(product, "CustomAction", Id=action, FileKey="f" + component_id("sidraviamanager.exe"),
                ExeCommand=command, Return="ignore")
        element(sequence, "Custom", Action=action, After=previous).text = f'{FIRST_INSTALL} AND {condition}'
        previous = action
    element(product, "Binary", Id=UNINSTALL_MANAGER, SourceFile="payload/sidraviamanager.exe")
    element(product, "CustomAction", Id=CLEANUP_STAMP, Property="SIDRAVIACLEANUPREQUEST", Value=CLEANUP_STAMP_VALUE)
    element(ui_sequence, "Custom", Action=CLEANUP_STAMP, Sequence=str(CLEANUP_STAMP_SEQUENCE)).text = (
        'UILevel >= 5 AND Installed AND REMOVE="ALL" AND NOT UPGRADINGPRODUCTCODE '
        'AND SidraviaCleanData="1" AND SIDRAVIACLEANUPACCEPTED="1" AND NOT RollbackDisabled')


def author_shortcuts(target, desktop, namespace):
    menu = element(target, "Directory", Id="ProgramMenuFolder")
    menu = element(menu, "Directory", Id="SidraviaProgramMenu", Name="Sidravia")
    desktop_folder = element(target, "Directory", Id="DesktopFolder")
    shortcuts = (
        (menu, "SidraviaStartMenu", "StartMenuShortcut", "StartMenu", "1",
         f'(SIDRAVIACOREONLY OR SIDRAVIANOSTARTMENU = "1") AND {FIRST_INSTALL}'),
        (desktop_folder, "SidraviaDesktopShortcut", "DesktopShortcut", "Desktop", "200",
         f'(NOT SIDRAVIACOREONLY AND SIDRAVIADESKTOPSHORTCUT = "1") AND {FIRST_INSTALL}'),
    )
    for folder, shortcut_name, feature_name, identity, default_level, condition in shortcuts:
        feature = element(desktop, "Feature", Id=feature_name, Level=default_level)
        element(feature, "Condition", Level="200" if default_level == "1" else "1").text = condition
        shortcut_id = component_id(f"{identity}/Sidravia.lnk", namespace)
        shortcut = element(folder, "Component", Id="c" + shortcut_id,
                           Guid=guid(uuid.UUID(shortcut_id)), Win64="yes")
        element(shortcut, "RegistryValue", Root="HKLM" if namespace == MACHINE_UPGRADE else "HKCU", Key=FILES_KEY,
                Name=shortcut_id, Type="string", Value="1", KeyPath="yes")
        element(shortcut, "Shortcut", Id=shortcut_name, Name="Sidravia",
                Target=f"[#f{component_id('Sidravia.exe', namespace)}]", WorkingDirectory=INSTALL_DIRECTORY)
        if folder is menu:
            element(shortcut, "RemoveFolder", Id="RemoveSidraviaProgramMenu", On="uninstall")
        element(feature, "ComponentRef", Id="c" + shortcut_id)


def product_identity(namespace, target, version, upgrade_trial):
    if upgrade_trial:
        if namespace != MACHINE_UPGRADE or target != "x64" or version not in ("0.8.1", "0.8.2"):
            raise ValueError("Upgrade trial requires the isolated x64 machine pair")
        return guid(uuid.uuid5(namespace, f"x64:upgrade-trial:{version}"))
    return guid(uuid.uuid5(namespace, f"{target}:{version}"))


def author(payload, inputs, desktop_paths, work, *, machine=False, upgrade_trial=False):
    namespace = MACHINE_UPGRADE if machine else UPGRADE
    version = inputs["productVersion"]
    target = ARCHITECTURES[inputs["target"].split("-")[1]]
    if "Sidravia.exe" not in desktop_paths:
        raise ValueError("the Desktop feature requires the native Sidravia executable")
    identity = product_identity(namespace, target, version, upgrade_trial)
    if machine and target != "x64":
        raise ValueError("Machine service requires x64")
    replacing = machine and (not upgrade_trial or identity == TRIAL_B)
    root = element(None, "Wix")
    product = element(root, "Product", Name="Sidravia", Manufacturer="Sidravia",
                      Id=identity, UpgradeCode=guid(namespace),
                      Version=version, Language="1033", Codepage="936")
    element(product, "Package", Id="*", InstallerVersion="500", Compressed="yes", InstallScope="perMachine" if machine else "perUser")
    if machine:
        element(product, "Condition", Message="需要系统级安装 / Per-machine installation required.").text = (
            TRIAL_CONDITION if upgrade_trial else MACHINE_CONDITION
        )
        conflict = "SIDRAVIAEXISTINGFILES"
        message = "请先卸载当前用户安装的 Sidravia / Uninstall the current user's Sidravia first."
    else:
        element(product, "Condition", Message="此安装包仅供当前用户安装 / This package is per-user only.").text = USER_CONDITION
        conflict = "SIDRAVIAEXISTINGMACHINEFILES"
        message = "请先卸载系统级 Sidravia / Uninstall the machine-wide Sidravia first."
    # The other visible path also blocks a major upgrade, but never removal.
    # LocalAppDataFolder cannot establish whether another user has installed it.
    element(product, "Condition", Message=message).text = f"Installed OR NOT {conflict}"
    element(product, "Media", Id="1", Cabinet="payload.cab", EmbedCab="yes")

    upgrade = element(product, "Upgrade", Id=guid(namespace))
    if upgrade_trial and replacing:
        element(upgrade, "UpgradeVersion", Minimum="0.8.1", IncludeMinimum="yes", Maximum=version,
                IncludeMaximum="no", MigrateFeatures="yes", Property="SIDRAVIA_REPLACED_PRODUCTS")
        element(upgrade, "UpgradeVersion", Minimum=version, IncludeMinimum="yes", OnlyDetect="yes",
                Property="SIDRAVIA_NEWER_PRODUCTS")
        element(product, "Condition", Message="Expected the isolated trial predecessor.").text = TRIAL_GATE
    elif upgrade_trial:
        element(upgrade, "UpgradeVersion", Minimum="0.0.0", IncludeMinimum="yes", OnlyDetect="yes",
                Property="SIDRAVIA_MACHINE_PRODUCTS")
        element(product, "Condition", Message="Uninstall the previous machine test before installing.").text = (
            '(Installed AND REMOVE="ALL") OR (NOT Installed AND NOT SIDRAVIA_MACHINE_PRODUCTS)'
        )
    else:
        element(upgrade, "UpgradeVersion", Minimum="0.0.0", IncludeMinimum="yes", Maximum=version,
                IncludeMaximum="no", MigrateFeatures="yes", Property="SIDRAVIA_REPLACED_PRODUCTS")
        blocked = "SIDRAVIA_MACHINE_PRODUCTS" if machine else "SIDRAVIA_NEWER_PRODUCTS"
        element(upgrade, "UpgradeVersion", Minimum=version, IncludeMinimum="yes", OnlyDetect="yes",
                Property=blocked)
        element(product, "Condition", Message="已经安装了更高版本的 Sidravia / A later Sidravia version is already installed.").text = f"Installed OR NOT {blocked}"
    element(product, "Property", Id="ARPNOMODIFY", Value="1")
    element(product, "Property", Id="SIDRAVIACOREONLY", Secure="yes")
    if not upgrade_trial:
        for option in (SECURE_INSTALL_OPTIONS[:2] if machine else SECURE_INSTALL_OPTIONS):
            element(product, "Property", Id=option, Secure="yes")
    if not machine:
        element(product, "Property", Id="SidraviaLaunchAfterInstall", Value="1")
    element(product, "Property", Id=GENERATION_PROPERTY, Value="manual", Secure="yes")
    if not machine:
        element(product, "Property", Id="SIDRAVIAPRESERVEUSERINTEGRATION", Secure="yes")
    # ExecuteAction forwards feature values produced by the native UI costing
    # in a second sequence. Reject externally preselected features in the
    # first sequence and allow the service to receive the accepted selection.
    element(product, "Condition", Message="仅在首次安装时选择安装类型 / Select the installation type only when first installing Sidravia.").text = (
        '(SECONDSEQUENCE = "1") OR (NOT ADDLOCAL AND NOT ADDSOURCE AND NOT ADDDEFAULT AND NOT REINSTALL '
        'AND NOT ADVERTISE AND NOT COMPADDLOCAL AND NOT COMPADDSOURCE AND NOT COMPADDDEFAULT '
        'AND NOT FILEADDLOCAL AND NOT FILEADDSOURCE AND NOT FILEADDDEFAULT '
        'AND (NOT REMOVE OR (Installed AND REMOVE="ALL")))'
    )
    element(product, "Condition", Message="请先卸载旧版 Sidravia / Uninstall the earlier Sidravia before installing here.").text = (
        "Installed OR SIDRAVIA_REPLACED_PRODUCTS OR NOT SIDRAVIAEXISTINGMACHINEFILES" if replacing else
        "Installed OR NOT SIDRAVIAEXISTINGMACHINEFILES" if machine else
        "Installed OR SIDRAVIA_REPLACED_PRODUCTS OR NOT SIDRAVIAEXISTINGFILES"
    )
    if not machine:
        element(product, "Property", Id="SIDRAVIACLEANUPACCEPTED", Secure="yes")
        element(product, "Property", Id="SIDRAVIACLEANUPREQUEST", Secure="yes")
    if not upgrade_trial:
        element(product, "Binary", Id="SidraviaBrandRule", SourceFile="sidravia-brand-rule.bmp")
        element(product, "Binary", Id="SidraviaBrandIcon", SourceFile="sidravia-brand.ico")
        element(product, "UIRef", Id="SidraviaFirstInstall")
        element(product, "UIRef", Id="SidraviaUninstallUI")
    sequence = element(product, "InstallExecuteSequence")
    element(sequence, "AppSearch", Sequence="75")
    ui_sequence = element(product, "InstallUISequence")
    element(ui_sequence, "AppSearch", Sequence="75")
    element(ui_sequence, "LaunchConditions", Sequence="100")
    element(product, "CustomAction", Id="SetInstallLocation", Property="ARPINSTALLLOCATION", Value=f"[{INSTALL_DIRECTORY}]")
    element(sequence, "Custom", Action="SetInstallLocation", After="CostFinalize")
    if not upgrade_trial:
        author_choice_defaults(product, ui_sequence)
    if machine:
        if replacing:
            # Register the successor's reference to the stable Core daemon
            # before removal. Keep both operations in the rollback transaction.
            element(sequence, "RemoveExistingProducts", After="InstallExecute")
        element(product, "Binary", Id=SERVICE_CHECK_MANAGER, SourceFile="payload/sidraviamanager.exe")
        if not upgrade_trial:
            checker = payload.parent / INTEGRITY_EXE
            if (checker.is_symlink() or not checker.is_file() or not checker.stat().st_size or
                    digest(checker) != inputs.get("serviceCheckSha256")):
                raise ValueError("Machine service integrity checker missing or changed")
            (work / INTEGRITY_EXE).symlink_to(checker.resolve())
            element(product, "Binary", Id=INTEGRITY_BINARY, SourceFile=INTEGRITY_EXE)
    else:
        element(sequence, "RemoveExistingProducts", After="InstallFinalize")
        author_user_actions(product, sequence, ui_sequence)

    target = element(product, "Directory", Id="TARGETDIR", Name="SourceDir")
    if machine:
        programs = element(target, "Directory", Id="ProgramFiles64Folder")
    else:
        user = element(target, "Directory", Id="LocalAppDataFolder")
        programs = element(user, "Directory", Id="UserPrograms", Name="Programs")
    install = element(programs, "Directory", Id=INSTALL_DIRECTORY, Name="Sidravia")
    core = element(product, "Feature", Id="Core", Title="Sidravia Core", Level="1")
    # Unlike the shared payload components, these registrations belong to one
    # ProductCode, so two versions can remain active after a failed removal.
    registry_id = component_id(product.attrib["Id"] + "/InstallGeneration", namespace)
    generation = element(install, "Component", Id="c" + registry_id,
                         Guid=guid(uuid.UUID(registry_id)), Win64="yes")
    registry_root = "HKLM" if machine else "HKCU"
    element(generation, "RegistryValue", Root=registry_root, Key=GENERATION_KEY,
            Name=product.attrib["Id"], Type="string", Value=f"[{GENERATION_PROPERTY}]", KeyPath="yes")
    element(core, "ComponentRef", Id="c" + registry_id)
    desktop = element(product, "Feature", Id="Desktop", Title="Sidravia Desktop", Level="200" if upgrade_trial else "1")
    element(desktop, "Condition", Level="200").text = (
        f"SIDRAVIACOREONLY AND {FIRST_INSTALL}"
    )
    if not upgrade_trial:
        author_shortcuts(target, desktop, namespace)

    directories = {Path("."): install}
    for path in sorted(payload.rglob("*")):
        relative = path.relative_to(payload)
        stable_id = component_id(relative.as_posix(), namespace)
        parent = directories[relative.parent]
        if path.is_symlink():
            raise ValueError(f"symbolic link in payload: {relative}")
        if path.is_dir():
            directories[relative] = element(parent, "Directory", Id="d" + stable_id, Name=path.name)
        elif path.is_file():
            component = element(parent, "Component", Id="c" + stable_id,
                                Guid=guid(uuid.UUID(stable_id)), Win64="yes")
            file = element(component, "File", Id="f" + stable_id, Name=path.name,
                           Source=str(Path("payload", relative)))
            if machine and relative.as_posix() == SERVICE_EXE:
                file.set("KeyPath", "yes")
                element(component, "ServiceInstall", Id="SidraviaService", Name=SERVICE_NAME,
                        DisplayName=SERVICE_NAME, Type="ownProcess", Start="demand", ErrorControl="normal",
                        Vital="yes", Account="NT SERVICE\\" + SERVICE_NAME, Arguments="--windows-service " + SERVICE_NAME)
                element(component, "ServiceControl", Id="RemoveSidraviaService", Name=SERVICE_NAME,
                        Stop="uninstall", Remove="uninstall", Wait="yes")
            else:
                element(component, "RegistryValue", Root=registry_root, Key=FILES_KEY,
                        Name=stable_id, Type="string", Value="1", KeyPath="yes")
            feature = desktop if relative.as_posix() in desktop_paths else core
            element(feature, "ComponentRef", Id="c" + stable_id)
    if not upgrade_trial:
        author_localized_ui(product, ui_sequence, work, machine=machine)
    tree = ET.ElementTree(root)
    tree.write(work / "package.wxs", encoding="utf-8", xml_declaration=True)


def digest(path):
    with path.open("rb") as source:
        return hashlib.file_digest(source, "sha256").hexdigest()


def validate_payload(payload, inputs, build_id):
    manifest = json.loads((payload / "sidravia-files.json").read_bytes())
    target = f'{manifest["os"]}-{manifest["arch"]}'
    if (target, manifest["version"], manifest["payloadKind"], manifest["buildId"]) != (
        inputs["target"], inputs["version"], "gui", build_id
    ):
        raise ValueError("MSI input and native file manifest describe different builds")
    files = {path.relative_to(payload).as_posix(): path for path in payload.rglob("*") if path.is_file()}
    files.pop("sidravia-files.json")
    indexed = {item["path"]: item for item in manifest["files"]}
    desktop = set(manifest["desktopFiles"])
    if set(files) != set(indexed) or not desktop < set(files):
        raise ValueError("MSI payload files differ from the native file manifest")
    for name, path in files.items():
        if (path.stat().st_size, digest(path)) != (indexed[name]["size"], indexed[name]["sha256"]):
            raise ValueError(f"MSI payload file changed: {name}")
    return desktop


def msi_table(msiinfo, package, table):
    data = subprocess.check_output([msiinfo, "export", package, table], text=True)
    return [row.split("\t") for row in data.splitlines()[3:]]


def verify_wizard(msiinfo, package, *, machine=False):
    ui = {row[0]: row[1:] for row in msi_table(msiinfo, package, "InstallUISequence")}
    execute = {row[0]: row[1:] for row in msi_table(msiinfo, package, "InstallExecuteSequence")}
    actions = {row[0]: row[1:4] for row in msi_table(msiinfo, package, "CustomAction")}
    controls = {(row[0], row[1]): row for row in msi_table(msiinfo, package, "Control")}
    events = {tuple(row) for row in msi_table(msiinfo, package, "ControlEvent")}
    for dialog in ("SidraviaLicense", "SidraviaComponents", "SidraviaIntegration", "SidraviaSetupComplete"):
        if controls[dialog, "BrandRule"][9] != "SidraviaBrandRule" or (
                controls[dialog, "BrandIcon"][9] != "SidraviaBrandIcon"):
            raise ValueError("MSI wizard pages must include the Sidravia brand assets")
    if not any(action in ui and ui[action][0] == "UserLanguageID = 2052" and
               int(ui[action][1]) < int(ui["SidraviaLicense"][1])
               for action, row in actions.items() if row[0] == "51" and row[2] == "安装完成"):
        raise ValueError("MSI must preserve Chinese text and apply it before showing the wizard")
    license_control = controls["SidraviaLicense", "License"]
    if license_control[2] != "ScrollableText" or license_control[9] != license_rtf():
        raise ValueError("MSI must contain the complete license in a scrollable control")
    for action, choice in (("DefaultDesktopChoice", "SidraviaInstallGUI"),
                           ("DefaultStartMenuChoice", "SidraviaCreateStartMenu")):
        if actions[action] != ["51", choice, "1"] or not (
                int(ui["LaunchConditions"][1]) < int(ui[action][1]) < int(ui["SidraviaLicense"][1])):
            raise ValueError("MSI must establish the component and shortcut defaults before the wizard")
    if not {("SidraviaLicense", "Next", "NewDialog", "SidraviaComponents", 'SidraviaAcceptLicense = "1"', "1"),
            ("SidraviaComponents", "Next", "NewDialog", "SidraviaIntegration", "1", "1"),
            ("SidraviaIntegration", "Install", "EndDialog", "Return", 'SidraviaAcceptLicense = "1"', "6"),
            ("SidraviaSetupComplete", "Finish", "EndDialog", "Return", "1", "1" if machine else "2")} <= events:
        raise ValueError("MSI must enforce license acceptance and offer a completion page")
    if [name for name, row in ui.items() if row[1] == "-1"] != ["SidraviaSetupComplete"]:
        raise ValueError("MSI must show the completion page only on success")
    if machine:
        if (any(r[2] == "DoAction" for r in events) or
                ("SidraviaIntegration", "ServiceHelp") not in controls or
                any(key in {"Launch", "Autostart", "Path", "Cleanup"} for _, key in controls) or
                ui["SidraviaSetupComplete"][0] != "SidraviaFirstInstallAccepted"):
            raise ValueError("System setup must not launch applications or offer per-user actions")
    else:
        launch = ("SidraviaSetupComplete", "Finish", "DoAction", "LaunchSidravia",
                  'SidraviaFirstInstallAccepted AND NOT SIDRAVIACOREONLY AND SidraviaLaunchAfterInstall = "1"', "1")
        if (launch not in events or actions["LaunchSidravia"] != ["210", "f" + component_id("Sidravia.exe"), ""]
                or "LaunchSidravia" in execute):
            raise ValueError("MSI launch must be asynchronous and run only after a successful interactive installation")
        manager = "f" + component_id("sidraviamanager.exe")
        for action, command, condition in INTEGRATION_ACTIONS:
            if actions[action] != ["82", manager, command] or execute[action][0] != f"{FIRST_INSTALL} AND {condition}" or (
                    int(execute[action][1]) <= int(execute["InstallFinalize"][1])):
                raise ValueError("MSI must run user integration only after committing a first installation")
    features = {row[0]: row for row in msi_table(msiinfo, package, "Feature")}
    if any(features[name][1] != "Desktop" or features[name][5] != level
           for name, level in (("StartMenuShortcut", "1"), ("DesktopShortcut", "200"))):
        raise ValueError("MSI shortcut choices must be optional children of the desktop feature")


def verify_tables(msiinfo, package, inputs, payload, *, machine=False, upgrade_trial=False):
    namespace = MACHINE_UPGRADE if machine else UPGRADE
    files = {row[0]: row for row in msi_table(msiinfo, package, "File")}
    hashed = {row[0] for row in msi_table(msiinfo, package, "MsiFileHash")}
    expected = {"f" + component_id(p.relative_to(payload).as_posix(), namespace) for p in payload.rglob("*") if p.is_file()}
    if set(files) != expected or hashed != {key for key, row in files.items() if not row[4]}:
        raise ValueError("MSI file version and hash coverage does not match the staged payload")
    properties = dict(row[:2] for row in msi_table(msiinfo, package, "Property"))
    product_code = properties["ProductCode"]
    arch = ARCHITECTURES[inputs["target"].split("-")[1]]
    if (properties["UpgradeCode"] != guid(namespace) or
            product_code != product_identity(namespace, arch, inputs["productVersion"], upgrade_trial) or
            properties.get("ALLUSERS") != ("1" if machine else None) or "MSIINSTALLPERUSER" in properties):
        raise ValueError("MSI product identity or scope mismatch")
    expected_generation = ["2" if machine else "1", GENERATION_KEY, product_code, f"[{GENERATION_PROPERTY}]",
                           "c" + component_id(product_code + "/InstallGeneration", namespace)]
    if not any(row[1:] == expected_generation for row in msi_table(msiinfo, package, "Registry")):
        raise ValueError("MSI must own a per-product installation generation")
    desktop = files["f" + component_id("Sidravia.exe", namespace)]
    exact_version = inputs["version"].split("-")[0] + "." + str(inputs["fileBuild"])
    if desktop[4] != exact_version or desktop[5] != "1033":
        raise ValueError(f"native Sidravia PE version/language must be {exact_version}/1033, got {desktop[4:6]}")
    ui_actions = {row[0]: int(row[2]) for row in msi_table(msiinfo, package, "InstallUISequence")}
    if not upgrade_trial and not (ui_actions["FindRelatedProducts"] < ui_actions["AppSearch"] <
                            ui_actions["LaunchConditions"] < ui_actions["SidraviaLicense"] < ui_actions["CostInitialize"]):
        raise ValueError("MSI must check local ownership before showing the first-install choice")
    execute_actions = {row[0]: int(row[2]) for row in msi_table(msiinfo, package, "InstallExecuteSequence")}
    if not execute_actions["FindRelatedProducts"] < execute_actions["AppSearch"] < execute_actions["LaunchConditions"]:
        raise ValueError("MSI unattended installations must check local ownership")
    verify_scope(msiinfo, package, machine, inputs["productVersion"], upgrade_trial=upgrade_trial)
    if machine:
        verify_machine(msiinfo, package, files, expected_generation[-1], payload, execute_actions,
                       checker_sha256=inputs.get("serviceCheckSha256"), upgrade_trial=upgrade_trial)
        verify_service(msiinfo, package, files, execute_actions, upgrade_trial=upgrade_trial)
        return
    tables = subprocess.check_output([msiinfo, "tables", package], text=True).splitlines()
    if {"ServiceInstall", "ServiceControl"} & set(tables):
        raise ValueError("Per-user MSI cannot register or control a service")
    if not execute_actions["InstallFinalize"] < execute_actions["RemoveExistingProducts"]:
        raise ValueError("MSI must commit the new product before removing the old version")
    uninstall = next((row for row in msi_table(msiinfo, package, "CustomAction") if row[0] == UNINSTALL_ACTION), None)
    if uninstall is None or uninstall[1:4] != [str(UNINSTALL_ACTION_TYPE), UNINSTALL_MANAGER, UNINSTALL_COMMAND]:
        raise ValueError("MSI must run its impersonated integration cleanup only on commit")
    uninstall_sequence = [UNINSTALL_ACTION, UNINSTALL_CONDITION, str(UNINSTALL_ACTION_SEQUENCE)]
    if uninstall_sequence not in msi_table(msiinfo, package, "InstallExecuteSequence") or not (
            execute_actions["InstallInitialize"] < UNINSTALL_ACTION_SEQUENCE < execute_actions["InstallFinalize"]):
        raise ValueError("MSI must queue integration cleanup only for manual full removal")
    cleanup = next((row for row in msi_table(msiinfo, package, "CustomAction") if row[0] == CLEANUP_ACTION), None)
    if cleanup is None or cleanup[1:4] != [str(UNINSTALL_ACTION_TYPE), UNINSTALL_MANAGER, CLEANUP_COMMAND]:
        raise ValueError("MSI must use the impersonated commit action for optional data cleanup")
    if [CLEANUP_ACTION, CLEANUP_CONDITION, str(CLEANUP_ACTION_SEQUENCE)] not in msi_table(msiinfo, package, "InstallExecuteSequence") or not (
            UNINSTALL_ACTION_SEQUENCE < CLEANUP_AUTHORIZE_SEQUENCE < CLEANUP_ACTION_SEQUENCE < execute_actions["InstallFinalize"]):
        raise ValueError("MSI must schedule optional data cleanup after integration cleanup")
    authorize = next((row for row in msi_table(msiinfo, package, "CustomAction") if row[0] == CLEANUP_AUTHORIZE), None)
    if authorize is None or authorize[1:4] != [str(CLEANUP_AUTHORIZE_TYPE), UNINSTALL_MANAGER, CLEANUP_AUTHORIZE_COMMAND]:
        raise ValueError("MSI must bind user-data cleanup to the uninstall request")
    if [CLEANUP_AUTHORIZE, CLEANUP_CONDITION, str(CLEANUP_AUTHORIZE_SEQUENCE)] not in msi_table(msiinfo, package, "InstallExecuteSequence") or not (
            execute_actions["InstallInitialize"] < CLEANUP_AUTHORIZE_SEQUENCE < execute_actions["RemoveRegistryValues"]):
        raise ValueError("MSI must authorize cleanup before removing the per-product generation marker")
    stamp = next((row for row in msi_table(msiinfo, package, "CustomAction") if row[0] == CLEANUP_STAMP), None)
    if stamp is None or stamp[1:4] != ["51", "SIDRAVIACLEANUPREQUEST", CLEANUP_STAMP_VALUE]:
        raise ValueError("MSI cleanup must carry the native UI client's request stamp")
    if not ui_actions["LaunchConditions"] < ui_actions["SidraviaUninstall"] < ui_actions[CLEANUP_STAMP] < ui_actions["ExecuteAction"]:
        raise ValueError("MSI must offer cleanup before the uninstall transaction")
    properties = dict(row[:2] for row in msi_table(msiinfo, package, "Property"))
    for name in ("SIDRAVIACLEANUPACCEPTED", "SIDRAVIACLEANUPREQUEST"):
        if name in properties or name not in properties["SecureCustomProperties"].split(";"):
            raise ValueError("MSI cleanup selection must be explicit and forwarded to execution")
    if ["SidraviaCleanData", "1"] not in msi_table(msiinfo, package, "CheckBox"):
        raise ValueError("MSI must expose the optional cleanup selection as a checkbox")
    consent = {tuple(row[2:5]) for row in msi_table(msiinfo, package, "ControlEvent")
               if row[:2] == ["SidraviaUninstall", "Remove"]}
    if not {("[SIDRAVIACLEANUPACCEPTED]", "1", 'SidraviaCleanData = "1"'),
            ("[SIDRAVIACLEANUPACCEPTED]", "{}", "NOT SidraviaCleanData")} <= consent:
        raise ValueError(f"MSI must accept cleanup only when the user selects the checkbox: {consent}")
    embedded = subprocess.check_output([msiinfo, "extract", package, "Binary." + UNINSTALL_MANAGER])
    if hashlib.sha256(embedded).hexdigest() != digest(payload / "sidraviamanager.exe"):
        raise ValueError("MSI commit action must use the exact packaged manager")
    directory = next(row for row in msi_table(msiinfo, package, "Directory") if row[0] == INSTALL_DIRECTORY)
    if directory[1:] != ["UserPrograms", "Sidravia"] or INSTALL_DIRECTORY.isupper():
        raise ValueError("MSI installation directory must be fixed and private")
    shortcuts = {row[0]: row for row in msi_table(msiinfo, package, "Shortcut")}
    if set(shortcuts) != {"SidraviaStartMenu", "SidraviaDesktopShortcut"} or any(
            row[4] != f"[#f{component_id('Sidravia.exe')}]" for row in shortcuts.values()):
        raise ValueError("MSI shortcuts must start the installed desktop directly")
    verify_wizard(msiinfo, package)


def verify_machine_ownership(msiinfo, package, files, generation, *, upgrade_trial=False):
    directory = next(row for row in msi_table(msiinfo, package, "Directory") if row[0] == INSTALL_DIRECTORY)
    if directory[1:] != ["ProgramFiles64Folder", "Sidravia"]:
        raise ValueError("Machine test requires the fixed 64-bit Program Files directory")
    components = {row[0]: row[1:] for row in msi_table(msiinfo, package, "Component")}
    identities = {generation} | {"c" + key[1:] for key in files}
    if not upgrade_trial:
        links = {row[0]: row for row in msi_table(msiinfo, package, "Shortcut")}
        associations = msi_table(msiinfo, package, "FeatureComponents")
        for shortcut, folder, name, feature in (
                ("SidraviaStartMenu", "SidraviaProgramMenu", "StartMenu", "StartMenuShortcut"),
                ("SidraviaDesktopShortcut", "DesktopFolder", "Desktop", "DesktopShortcut")):
            owner = "c" + component_id(f"{name}/Sidravia.lnk", MACHINE_UPGRADE)
            identities.add(owner)
            link = links.pop(shortcut)
            if (link[1:6] != [folder, "Sidravia", owner, f"[#f{component_id('Sidravia.exe', MACHINE_UPGRADE)}]", ""]
                    or link[11] != INSTALL_DIRECTORY or components[owner][1] != folder or
                    [f for f, c in associations if c == owner] != [feature]):
                raise ValueError("Invalid system shortcut target or feature")
        directories = {tuple(row) for row in msi_table(msiinfo, package, "Directory")}
        if links or not {("SidraviaProgramMenu", "ProgramMenuFolder", "Sidravia"),
                         ("ProgramMenuFolder", "TARGETDIR", "."), ("DesktopFolder", "TARGETDIR", ".")} <= directories:
            raise ValueError("Unexpected system shortcut directories")
        menu_owner = "c" + component_id("StartMenu/Sidravia.lnk", MACHINE_UPGRADE)
        if msi_table(msiinfo, package, "RemoveFile") != [
                ["RemoveSidraviaProgramMenu", menu_owner, "", "SidraviaProgramMenu", "2"]]:
            raise ValueError("Only remove the empty Sidravia program menu on uninstall")
        if {tuple(row) for row in msi_table(msiinfo, package, "Condition")} != {
                ("Desktop", "200", f"SIDRAVIACOREONLY AND {FIRST_INSTALL}"),
                ("DesktopShortcut", "1", f'(NOT SIDRAVIACOREONLY AND SIDRAVIADESKTOPSHORTCUT = "1") AND {FIRST_INSTALL}'),
                ("StartMenuShortcut", "200", f'(SIDRAVIACOREONLY OR SIDRAVIANOSTARTMENU = "1") AND {FIRST_INSTALL}')}:
            raise ValueError("System shortcuts must respect first-install feature selection")
    if {key: row[0] for key, row in components.items()} != {key: guid(uuid.UUID(key[1:])) for key in identities}:
        raise ValueError("Machine test component identity mismatch")

    # MSI may manage its own markers, never the operator grant or runtime
    # publication. Even Core-only installs need the manager for explicit consent.
    tables = set(subprocess.check_output([msiinfo, "tables", package], text=True).splitlines())
    if {"RemoveRegistry", "LockPermissions", "MsiLockPermissionsEx"} & tables:
        raise ValueError("Machine MSI must not remove registry entries or change permissions")
    daemon = "c" + component_id(SERVICE_EXE, MACHINE_UPGRADE)
    manager = "c" + component_id("sidraviamanager.exe", MACHINE_UPGRADE)
    code = dict(msi_table(msiinfo, package, "Property"))["ProductCode"]
    markers = {key: ["2", FILES_KEY, key[1:], "1"] for key in identities - {daemon, generation}}
    markers[generation] = ["2", GENERATION_KEY, code, f"[{GENERATION_PROPERTY}]"]
    for marker, root, path, name, value, owner in msi_table(msiinfo, package, "Registry"):
        if markers.pop(owner, None) != [root, path, name, value] or components[owner][2:] != ["260", "", marker]:
            raise ValueError("Machine registry ownership must be limited to MSI installation markers")
    if markers:
        raise ValueError("Machine MSI is missing installation markers")
    required = {daemon, manager, generation}
    associations = [(feature, key) for feature, key in msi_table(msiinfo, package, "FeatureComponents") if key in required]
    if sorted(associations) != sorted(("Core", key) for key in required):
        raise ValueError("Machine Core must own the service, manager and installation generation")
    installed = files.get("f" + manager[1:])
    if (not installed or installed[1] != manager or installed[2].split("|")[-1] != "sidraviamanager.exe" or
            components[manager][1] != INSTALL_DIRECTORY):
        raise ValueError("Machine manager must be installed alongside the service")


def verify_machine(msiinfo, package, files, generation, payload, sequence, *, checker_sha256, upgrade_trial=False):
    verify_machine_ownership(msiinfo, package, files, generation, upgrade_trial=upgrade_trial)
    embedded = subprocess.check_output([msiinfo, "extract", package, "Binary." + SERVICE_CHECK_MANAGER])
    if hashlib.sha256(embedded).hexdigest() != digest(payload / "sidraviamanager.exe"):
        raise ValueError("Machine preflight must use the exact packaged manager")
    actions = {row[0]: row[1:] for row in msi_table(msiinfo, package, "CustomAction")}
    expected = {
        "SetInstallLocation": ["51", "ARPINSTALLLOCATION", f"[{INSTALL_DIRECTORY}]", ""],
        "RejectServiceChange": ["19", "", "Unsupported service transaction.", ""],
    }
    steps = {row[0]: row[1:] for row in msi_table(msiinfo, package, "InstallExecuteSequence")}
    guard = REJECT_TRIAL_CHANGE if upgrade_trial else REJECT_SERVICE_CHANGE
    if not upgrade_trial or "RemoveExistingProducts" in sequence:
        if (steps.get("MigrateFeatureStates") != ["", "1200"] or
                steps.get("InstallExecute") != ["", "6500"] or
                steps.get("RemoveExistingProducts") != ["", "6501"] or
                sequence.get("InstallFinalize") != 6600):
            raise ValueError("Machine upgrades must migrate features and replace inside the transaction")
    if not upgrade_trial:
        if steps.get("InstallServices") != [CREATE_SERVICE, "5800"]:
            raise ValueError("Only a fresh machine installation may configure the service")
        integrity = subprocess.check_output([msiinfo, "extract", package, "Binary." + INTEGRITY_BINARY])
        if hashlib.sha256(integrity).hexdigest() != checker_sha256:
            raise ValueError("Embedded machine service integrity checker differs from the build input")
        expected[INTEGRITY_ACTION] = [str(INTEGRITY_TYPE), INTEGRITY_BINARY, "", ""]
        if (steps.get(INTEGRITY_ACTION) != [INTEGRITY_CONDITION, "1501"] or
                not sequence["InstallInitialize"] < 1501 < min(sequence["ProcessComponents"], sequence["StopServices"])):
            raise ValueError("Machine service integrity must be checked before transaction changes")
        verify_wizard(msiinfo, package, machine=True)
        expected["DefaultDesktopChoice"] = ["51", "SidraviaInstallGUI", "1", ""]
        expected["DefaultStartMenuChoice"] = ["51", "SidraviaCreateStartMenu", "1", ""]
        ui = {row[0]: row[1:] for row in msi_table(msiinfo, package, "InstallUISequence")}
        if INTEGRITY_ACTION in ui:
            raise ValueError("Machine service integrity check cannot run in the UI sequence")
        for name, row in actions.items():
            if re.fullmatch("TranslateSidraviaUILabel7[0-4][0-9]", name):
                label = name.removeprefix("Translate")
                if (row != ["51", label, row[2], ""] or not row[2] or
                        ui.get(name) != ["UserLanguageID = 2052", label[-3:]] or name in steps):
                    raise ValueError("Unexpected machine wizard translation")
                expected[name] = row
        if steps.keys() & {"DefaultDesktopChoice", "DefaultStartMenuChoice"}:
            raise ValueError("Wizard choices must not run during execution")
    if steps.get("RejectServiceChange") != [guard, "1450"]:
        raise ValueError("Machine test must reject unsupported service changes")
    checks = TRIAL_CHECKS if upgrade_trial else SERVICE_CHECKS
    for action, condition, position, command in checks:
        expected[action] = ["2", SERVICE_CHECK_MANAGER, service_check_command(command), ""]
        if steps.get(action) != [condition, str(position)]:
            raise ValueError("Missing machine service ownership check")
    if actions != expected or not sequence["InstallValidate"] < 1450 < checks[-1][2] < sequence["InstallInitialize"]:
        raise ValueError("Machine service ownership checks must complete before any change")


def service_check_command(command):
    base = f'msi {command} [ProductCode] "[{INSTALL_DIRECTORY}]{SERVICE_EXE}"'
    if command.startswith("check-trial-"):
        return base
    related = {
        "check-service-install": "[SIDRAVIA_REPLACED_PRODUCTS]",
        "check-service-remove": "",
        "check-service-replace": "[UPGRADINGPRODUCTCODE]",
    }[command]
    # Keep the last argument even when the property is absent on a fresh install.
    return f'{base} [ProductVersion] "{related}"'


def add_service_checks(msibuild, package, *, upgrade_trial=False):
    guard = REJECT_TRIAL_CHANGE if upgrade_trial else REJECT_SERVICE_CHANGE
    # Wixl emits Type 50 instead of Type 2 for an EXE stored in Binary.
    queries = [
        "INSERT INTO CustomAction (Action, Type, Target) VALUES "
        "('RejectServiceChange',19,'Unsupported service transaction.')",
        "INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES "
        f"('RejectServiceChange','{guard}',1450)",
    ]
    if not upgrade_trial:
        queries.extend([
            f"UPDATE InstallExecuteSequence SET `Condition` = '{CREATE_SERVICE}' WHERE Action = 'InstallServices'",
            "INSERT INTO CustomAction (Action, Type, Source) VALUES "
            f"('{INTEGRITY_ACTION}',{INTEGRITY_TYPE},'{INTEGRITY_BINARY}')",
            "INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES "
            f"('{INTEGRITY_ACTION}','{INTEGRITY_CONDITION}',1501)",
        ])
    for action, condition, position, command in (TRIAL_CHECKS if upgrade_trial else SERVICE_CHECKS):
        queries.extend([
            "INSERT INTO CustomAction (Action, Type, Source, Target) VALUES "
            f"('{action}',2,'{SERVICE_CHECK_MANAGER}','{service_check_command(command)}')",
            "INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES "
            f"('{action}','{condition}',{position})",
        ])
    subprocess.run([msibuild, package, *(arg for query in queries for arg in ("-q", query))], check=True)


def verify_service(msiinfo, package, files, actions, *, upgrade_trial=False):
    code = dict(msi_table(msiinfo, package, "Property"))["ProductCode"]
    if not upgrade_trial or code == TRIAL_B:
        if not (actions["CostFinalize"] < actions["MigrateFeatureStates"] < actions["InstallValidate"] <
                actions["ProcessComponents"] < actions["InstallServices"] < actions["PublishProduct"] <
                actions["InstallExecute"] < actions["RemoveExistingProducts"] < actions["InstallFinalize"]):
            raise ValueError("Machine upgrade must register the new product before removing its predecessor inside the transaction")
    elif "RemoveExistingProducts" in actions:
        raise ValueError("Machine test must not remove another product's service")
    if not (actions["InstallInitialize"] < actions["StopServices"] < actions["DeleteServices"] <
            actions["RemoveFiles"] < actions["InstallFiles"] < actions["InstallServices"] < actions["InstallFinalize"]):
        raise ValueError("Unexpected service transaction order")
    identity = component_id(SERVICE_EXE, MACHINE_UPGRADE)
    component, file = "c" + identity, "f" + identity
    keys = {row[0]: row[2:] for row in msi_table(msiinfo, package, "Component")}
    if (file not in files or keys.get(component) != [INSTALL_DIRECTORY, "256", "", file] or
            files[file][1] != component or files[file][2].split("|")[-1] != SERVICE_EXE or
            ["Core", component] not in msi_table(msiinfo, package, "FeatureComponents")):
        raise ValueError("Machine service requires the Core daemon executable as its component key path")
    # Own process, manual start, normal error control with the vital bit set.
    install = ["SidraviaService", "Sidravia", "Sidravia", "16", "3", "32769", "", "",
               r"NT SERVICE\Sidravia", "", "--windows-service Sidravia", component, ""]
    if msi_table(msiinfo, package, "ServiceInstall") != [install]:
        raise ValueError("Unexpected machine service identity, startup mode or arguments")
    # Only uninstall stop (32) and uninstall delete (128), no start event.
    control = ["RemoveSidraviaService", "Sidravia", "160", "", "1", component]
    if msi_table(msiinfo, package, "ServiceControl") != [control]:
        raise ValueError("Machine service must only stop and wait for removal on uninstall")


def verify_scope(msiinfo, package, machine, version, *, upgrade_trial=False):
    searches = {tuple(row) for row in msi_table(msiinfo, package, "AppSearch")}
    directories = {tuple(row) for row in msi_table(msiinfo, package, "DrLocator")}
    # No restrictions on the existing executable's version, size, date or language.
    signatures = {row[0] for row in msi_table(msiinfo, package, "Signature")
                  if row[1] == "sidraviactl.exe" and not any(row[2:])}
    for prop, signature, path in (
            ("SIDRAVIAEXISTINGFILES", "ExistingSidraviaFiles", r"[LocalAppDataFolder]Programs\Sidravia"),
            ("SIDRAVIAEXISTINGMACHINEFILES", "ExistingMachineFiles", "[ProgramFiles64Folder]Sidravia")):
        if ((prop, signature) not in searches or (signature, "", path, "0") not in directories or
                signature not in signatures):
            raise ValueError(f"MSI must check for sidraviactl.exe directly under {path}")

    conditions = {row[0] for row in msi_table(msiinfo, package, "LaunchCondition")}
    upgrades = {tuple(row) for row in msi_table(msiinfo, package, "Upgrade")}
    if upgrade_trial:
        properties = dict(msi_table(msiinfo, package, "Property"))
        features = {row[0]: row[5] for row in msi_table(msiinfo, package, "Feature")}
        if (not machine or version not in ("0.8.1", "0.8.2") or
                properties.get("ProductCode") != (TRIAL_A if version == "0.8.1" else TRIAL_B) or
                properties.get("ProductVersion") != version or features != {"Core": "1", "Desktop": "200"}):
            raise ValueError("Unexpected upgrade trial identity or features")
    if upgrade_trial and version == "0.8.2":
        if not {
            TRIAL_CONDITION, TRIAL_GATE, "Installed OR NOT SIDRAVIAEXISTINGFILES",
            "Installed OR SIDRAVIA_REPLACED_PRODUCTS OR NOT SIDRAVIAEXISTINGMACHINEFILES",
        } <= conditions or upgrades != {
            (guid(MACHINE_UPGRADE), "0.8.1", version, "", "257", "", "SIDRAVIA_REPLACED_PRODUCTS"),
            (guid(MACHINE_UPGRADE), version, "", "", "258", "", "SIDRAVIA_NEWER_PRODUCTS"),
        }:
            raise ValueError("Trial upgrade must require only the exact predecessor")
    elif upgrade_trial:
        if not {
            TRIAL_CONDITION,
            "Installed OR NOT SIDRAVIAEXISTINGFILES",
            "Installed OR NOT SIDRAVIAEXISTINGMACHINEFILES",
            '(Installed AND REMOVE="ALL") OR (NOT Installed AND NOT SIDRAVIA_MACHINE_PRODUCTS)',
        } <= conditions or upgrades != {
            (guid(MACHINE_UPGRADE), "0.0.0", "", "", "258", "", "SIDRAVIA_MACHINE_PRODUCTS"),
        }:
            raise ValueError("Machine test must detect related products without replacing them")
    elif machine:
        if not {
            MACHINE_CONDITION,
            "Installed OR NOT SIDRAVIAEXISTINGFILES",
            "Installed OR SIDRAVIA_REPLACED_PRODUCTS OR NOT SIDRAVIAEXISTINGMACHINEFILES",
            "Installed OR NOT SIDRAVIA_MACHINE_PRODUCTS",
        } <= conditions or upgrades != {
            (guid(MACHINE_UPGRADE), "0.0.0", version, "", "257", "", "SIDRAVIA_REPLACED_PRODUCTS"),
            (guid(MACHINE_UPGRADE), version, "", "", "258", "", "SIDRAVIA_MACHINE_PRODUCTS"),
        }:
            raise ValueError("Machine MSI must migrate only older products in the same scope")
    elif not {
        USER_CONDITION,
        "Installed OR NOT SIDRAVIAEXISTINGMACHINEFILES",
        "Installed OR SIDRAVIA_REPLACED_PRODUCTS OR NOT SIDRAVIAEXISTINGFILES",
        "Installed OR NOT SIDRAVIA_NEWER_PRODUCTS",
    } <= conditions or upgrades != {
        (guid(UPGRADE), "0.0.0", version, "", "257", "", "SIDRAVIA_REPLACED_PRODUCTS"),
        (guid(UPGRADE), version, "", "", "258", "", "SIDRAVIA_NEWER_PRODUCTS"),
    }:
        raise ValueError("User MSI must migrate only older products in the same scope")


def prepare_wizard(work, *, machine=False):
    (work / "sidravia-license.rtf").write_text(license_rtf(), encoding="ascii")
    (work / "sidravia-brand-rule.bmp").write_bytes(brand_rule_bitmap())
    (work / "sidravia-brand.ico").write_bytes(INSTALLER_ICON.read_bytes())
    return WIZARD_FRAGMENTS


def main():
    parser = ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--upgrade-trial", action="store_true",
                        help="only for disposable Core-only 0.8.1 to 0.8.2 machine upgrade trials")
    scope = parser.add_mutually_exclusive_group()
    scope.add_argument("--machine", action="store_true", help="build the x64 system installer")
    scope.add_argument("--experimental-machine", action="store_true", help="retain internal test package naming")
    parser.add_argument("--wixl", type=Path, required=True)
    parser.add_argument("--wixl-extensions", type=Path, required=True)
    parser.add_argument("--msiinfo", type=Path, required=True)
    parser.add_argument("--msibuild", type=Path, required=True)
    parser.add_argument("--msiextract", type=Path, required=True)
    parser.add_argument("--input", type=Path, required=True, help="native distribution msi-input directory")
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--receipt", type=Path, required=True)
    parser.add_argument("--build-id", required=True)
    args = parser.parse_args()
    source = args.input.resolve()
    output = args.output.absolute()
    receipt = args.receipt.absolute()
    payload = source / "payload"
    inputs = json.loads((source / "installer.json").read_bytes())
    machine = args.machine or args.experimental_machine
    if machine and inputs["target"] != "windows-amd64":
        parser.error("system installation is limited to windows-amd64")
    if args.upgrade_trial and (not args.experimental_machine or inputs["productVersion"] not in ("0.8.1", "0.8.2")):
        parser.error("the upgrade trial requires the 0.8.1 or 0.8.2 experimental machine package")
    suffix = "system-setup" if args.machine else "setup"
    if args.experimental_machine:
        suffix = "upgrade-trial" if args.upgrade_trial else "machine-test"
    if output.exists() or output.is_symlink() or output.name != f'sidravia-v{inputs["version"]}-{inputs["target"]}-{suffix}.msi':
        parser.error(f"expected a new canonical Sidravia {suffix}.msi output")
    if receipt.parent != output.parent or receipt.exists() or receipt.is_symlink():
        parser.error("expected a new receipt beside the MSI output")
    if subprocess.check_output([args.wixl.resolve(), "--version"], text=True).strip() != "0.106-fa7662a":
        parser.error("expected the fixed Wixl build 0.106-fa7662a")
    target = ARCHITECTURES[inputs["target"].split("-")[1]]
    authoring = Path(__file__).resolve().parent
    with tempfile.TemporaryDirectory(dir=output.parent) as tmp:
        work = Path(tmp)
        (work / "payload").symlink_to(payload, target_is_directory=True)
        desktop = validate_payload(payload, inputs, args.build_id)
        author(payload, inputs, desktop, work, machine=machine, upgrade_trial=args.upgrade_trial)
        fragments = () if args.upgrade_trial else prepare_wizard(work, machine=machine)
        package = work / "candidate.msi"
        extensions = [] if args.upgrade_trial else ["--ext", "ui", "--extdir", args.wixl_extensions.resolve()]
        subprocess.run([args.wixl.resolve(), "-a", target, *extensions, "-o", package, "package.wxs", *fragments],
                       cwd=work, check=True)
        # Wixl does not yet author DirectorySearch. Add the standard Installer
        # tables before signing so an unmanaged payload is never overwritten.
        subprocess.run([args.msibuild.resolve(), package, "-i", authoring / "existing_installation" / "AppSearch.idt",
                        "-i", authoring / "existing_installation" / "DrLocator.idt",
                        "-i", authoring / "existing_installation" / "Signature.idt"], check=True)
        if machine:
            add_service_checks(args.msibuild.resolve(), package, upgrade_trial=args.upgrade_trial)
        else:
            # The pinned Wixl supports Binary streams but emits Type 50 for EXE
            # actions with no FileKey. Type 2 formats the executable's command line
            # while scheduling it. Passing [CustomActionData] as Target loses the
            # command line even when the script captures CustomActionData itself.
            subprocess.run([args.msibuild.resolve(), package, "-q",
                            f"INSERT INTO CustomAction (Action, Type, Source, Target) VALUES "
                            f"('{UNINSTALL_ACTION}',{UNINSTALL_ACTION_TYPE},'{UNINSTALL_MANAGER}','{UNINSTALL_COMMAND}')",
                            "-q", f"INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES "
                            f"('{UNINSTALL_ACTION}','{UNINSTALL_CONDITION}',{UNINSTALL_ACTION_SEQUENCE})",
                            "-q", "INSERT INTO CustomAction (Action, Type, Source, Target) VALUES "
                            f"('{CLEANUP_ACTION}',{UNINSTALL_ACTION_TYPE},'{UNINSTALL_MANAGER}','{CLEANUP_COMMAND}')",
                            "-q", "INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES "
                            f"('{CLEANUP_ACTION}','{CLEANUP_CONDITION}',{CLEANUP_ACTION_SEQUENCE})",
                            "-q", "INSERT INTO CustomAction (Action, Type, Source, Target) VALUES "
                            f"('{CLEANUP_AUTHORIZE}',{CLEANUP_AUTHORIZE_TYPE},'{UNINSTALL_MANAGER}','{CLEANUP_AUTHORIZE_COMMAND}')",
                            "-q", "INSERT INTO InstallExecuteSequence (Action, Condition, Sequence) VALUES "
                            f"('{CLEANUP_AUTHORIZE}','{CLEANUP_CONDITION}',{CLEANUP_AUTHORIZE_SEQUENCE})"], check=True)
        verify_tables(args.msiinfo.resolve(), package, inputs, payload, machine=machine, upgrade_trial=args.upgrade_trial)
        path_prefix = "Sidravia/" if machine else "Programs/Sidravia/"
        expected = {path_prefix + path.relative_to(payload).as_posix() for path in payload.rglob("*") if path.is_file()}
        listed = subprocess.check_output([args.msiextract.resolve(), "-l", package], text=True).splitlines()
        if len(listed) != len(expected) or set(listed) != expected:
            raise ValueError("MSI cabinet paths differ from the native distribution")
        extracted = work / "extracted"
        extracted.mkdir()
        subprocess.run([args.msiextract.resolve(), "-C", extracted, package], stdout=subprocess.DEVNULL, check=True)
        for name in listed:
            if digest(extracted / name) != digest(payload / name.removeprefix(path_prefix)):
                raise ValueError(f"MSI cabinet content differs from the native distribution: {name}")
        report = {
            "schemaVersion": 1, "version": inputs["version"], "target": inputs["target"],
            "buildId": args.build_id, "productVersion": inputs["productVersion"], "name": output.name,
            "size": package.stat().st_size, "sha256": digest(package),
            "filesSha256": digest(extracted / path_prefix / "sidravia-files.json"),
        }
        captured = work / "receipt.json"
        captured.write_text(json.dumps(report, sort_keys=True) + "\n", encoding="utf-8")
        output.hardlink_to(package)
        try:
            receipt.hardlink_to(captured)
        except OSError:
            output.unlink()
            raise


if __name__ == "__main__":
    main()
