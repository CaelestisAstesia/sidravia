"""Run the two exact, unmodified setup packages in one isolated Windows user profile."""
from pathlib import Path
import ctypes
from ctypes import wintypes
import hashlib
import json
import os
import re
import subprocess
import sys
import time
import uuid

from windows_arm64_smoke import WindowsProcesses, wait_runtime, require

ROOT = Path(__file__).resolve().parent
FIXTURES = ROOT / 'fixtures'
EVIDENCE = ROOT / 'result'
INSTALL = Path(os.environ['LOCALAPPDATA']) / 'Programs' / 'Sidravia'
CONFIG = Path(os.environ['APPDATA']) / 'Sidravia'
RUNTIME = Path(os.environ['LOCALAPPDATA']) / 'Sidravia' / 'runtime.json'
SYSTEM = Path(os.environ['SystemRoot']) / 'System32'
MSIEXEC = SYSTEM / 'msiexec.exe'
POWERSHELL = SYSTEM / 'WindowsPowerShell' / 'v1.0' / 'powershell.exe'
OLD_VERSION = '0.6.0-alpha.1'
OLD_SHA = 'dd44ed62539217439f60060856c2e82dccfe429c7e252c3a6b8c69a714db7627'
VERSION = '0.7.0-alpha.1'
CANDIDATE_SHA = 'aa1b43b8424ba56a9d1cff761043d06e84cc9eb4a77b32f7f4b56411270dc069'
BUILD = '95653c2e0b0d2549ff71cae18ee1998705825811'
FIXTURE_NAME = 'ARM64 offline fixture'
FIXTURE_ID = 'arm64-release-fixture'


def sha(path):
    with path.open('rb') as file:
        return hashlib.file_digest(file, 'sha256').hexdigest()


def run(argv, *, timeout=35, input=None):
    completed = subprocess.run(argv, input=input, timeout=timeout, capture_output=True)
    require(completed.returncode == 0, f'{Path(argv[0]).name}_exit_{completed.returncode}')
    return completed.stdout.decode('utf-8-sig').strip()


def product_code(msi):
    # Inputs are the verified copies in this session's temporary workspace.
    source = str(msi).replace("'", "''")
    script = (
        "$ErrorActionPreference = 'Stop'; "
        "$installer = New-Object -ComObject WindowsInstaller.Installer; "
        f"$db = $installer.OpenDatabase('{source}', [int]0); "
        "$view = $db.OpenView('SELECT `Value` FROM `Property` WHERE `Property`=''ProductCode'''); "
        "$null = $view.Execute(); $row = $view.Fetch(); "
        "$row.GetType().InvokeMember('StringData', [Reflection.BindingFlags]::GetProperty, $null, $row, @(1))"
    )
    code = run([str(POWERSHELL), '-NoProfile', '-NonInteractive', '-Command', script])
    require(re.fullmatch(r'\{[A-Fa-f0-9-]{36}\}', code), 'msi_product_code_invalid')
    return code


def installed(code):
    query = ctypes.WinDLL('msi', use_last_error=True).MsiQueryProductStateW
    query.argtypes = (wintypes.LPCWSTR,)
    query.restype = ctypes.c_int
    return query(code) == 5  # INSTALLSTATE_DEFAULT: installed for this user.


def msi_operation(option, target, name):
    run([str(MSIEXEC), option, str(target), '/qn', '/norestart',
         '/L*V', str(EVIDENCE / f'{name}.msi.log'), 'SidraviaLaunchAfterInstall=0'], timeout=60)


def first_install(msi, composition):
    argv = [str(MSIEXEC), '/i', str(msi), '/qf', '/norestart',
            '/L*V', str(EVIDENCE / 'first-install.msi.log'), 'SidraviaLaunchAfterInstall=0']
    with subprocess.Popen(argv, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL) as worker:
        try:
            run([str(POWERSHELL), '-NoProfile', '-NonInteractive', '-File', str(ROOT / 'install-choice.ps1'),
                 '-Composition', composition, '-Evidence', str(EVIDENCE / 'first-install-choice.json')], timeout=32)
            require(worker.wait(timeout=60) == 0, 'msi_first_install_failed')
        finally:
            if worker.poll() is None:
                worker.kill()
                worker.wait(timeout=10)


def ctl(*arguments, secret=None):
    return run([str(INSTALL / 'sidraviactl.exe'), *arguments], timeout=25, input=secret)


def active_receipt(desktop):
    mode = 'desktop' if desktop else 'headless'
    processes = WindowsProcesses()
    ctl_exe = INSTALL / 'sidraviactl.exe'
    daemon_exe = INSTALL / 'sidraviad.exe'
    gui_exe = INSTALL / 'Sidravia.exe'
    child = None
    try:
        if desktop:
            child = subprocess.Popen([str(gui_exe), '--skip-auto-login', '--start-visible'],
                                     cwd=INSTALL, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL)
            gui = processes.inspect(child.pid, gui_exe)
        else:
            gui = None
            ctl('daemon', 'start')
        runtime = wait_runtime(RUNTIME, child)
        require(runtime.get('buildId') == BUILD and runtime.get('productVersion') == VERSION,
                'installed_daemon_runtime_identity_mismatch')
        daemon = processes.inspect(runtime['pid'], daemon_exe)
        require(all(token in ctl('daemon', 'status') for token in (mode, VERSION, BUILD)),
                'installed_ipc_identity_mismatch')
        check = json.loads(ctl('update', 'version'))
        require(check['ok'] and check['result']['buildId'] == BUILD and
                check['result']['productVersion'] == VERSION, 'installed_ctl_identity_mismatch')
        return dict(mode=mode, daemon=daemon, gui=gui, version=VERSION, buildId=BUILD)
    finally:
        if child is not None and child.poll() is None:
            child.terminate()
            child.wait(timeout=12)
        with_daemon = RUNTIME.exists()
        if desktop and with_daemon:
            deadline = time.monotonic() + 16
            while time.monotonic() < deadline and RUNTIME.exists():
                time.sleep(.2)
        if not desktop:
            ctl('daemon', 'stop')
        require(not RUNTIME.exists(), 'daemon_remained_after_owner_stop')


def verify_installed_payload(producer, desktop):
    index = INSTALL / 'sidravia-files.json'
    require(sha(index) == producer['filesSha256'], 'installed_index_does_not_match_exact_msi_receipt')
    ownership = json.loads(index.read_bytes())
    matched = []
    for name in ('sidraviactl.exe', 'sidraviad.exe', 'Sidravia.exe'):
        installed_path = INSTALL / name
        if name == 'Sidravia.exe' and not desktop:
            require(not installed_path.exists(), 'desktop_feature_installed_in_core_only_mode')
            continue
        (row,) = [entry for entry in ownership['files'] if entry['path'] == name]
        require(sha(installed_path) == row['sha256'], 'installed_program_mismatch')
        matched.append(name)
    return matched


def exercise(composition, result):
    desktop = composition == 'gui'
    old = FIXTURES / 'legacy.msi'
    candidate = FIXTURES / f'sidravia-v{VERSION}-windows-arm64-setup.msi'
    producer_path = candidate.with_name(candidate.name + '.json')
    producer = json.loads(producer_path.read_bytes())
    require(sha(old) == OLD_SHA, 'legacy_public_asset_sha256_mismatch')
    require(candidate.stat().st_size == 33744896 and sha(candidate) == CANDIDATE_SHA,
            'candidate_msi_pinned_size_or_sha256_mismatch')
    require((producer['productVersion'], producer['target'], producer['buildId'], producer['name'],
             producer['size'], producer['sha256']) ==
            (VERSION, 'windows-arm64', BUILD, candidate.name, candidate.stat().st_size, CANDIDATE_SHA),
            'candidate_producer_identity_mismatch')
    old_code, new_code = product_code(old), product_code(candidate)
    result['inputs'] = {'legacy': {'version': OLD_VERSION, 'sha256': OLD_SHA, 'productCode': old_code},
                        'candidate': {'version': VERSION, 'sha256': producer['sha256'], 'productCode': new_code,
                                      'producerSha256': sha(producer_path), 'buildId': BUILD}}
    require(old_code != new_code and not installed(old_code) and not installed(new_code) and not INSTALL.exists(),
            'installer_fixture_not_empty')
    try:
        first_install(old, composition)
        require(installed(old_code) and not installed(new_code), 'old_msi_registration_mismatch')
        require((INSTALL / 'Sidravia.exe').exists() == desktop, 'old_msi_feature_selection_mismatch')
        ctl('daemon', 'start')
        try:
            password = ('fixture-only-' + uuid.uuid4().hex + '\n').encode()
            ctl('config', 'create', '--id', FIXTURE_ID, '--name', FIXTURE_NAME, '--profile', 'jlu',
                '--username', 'fixture-account', '--password-stdin', '--password-storage', 'plaintext',
                '--allow-insecure-storage', secret=password)
        finally:
            ctl('daemon', 'stop')
        legacy_catalogs = sorted(CONFIG.glob('configurations*.json'))
        require(legacy_catalogs, 'old_msi_real_configuration_missing')
        original = {path.name: sha(path) for path in legacy_catalogs}
        result['legacyInstalled'] = True

        msi_operation('/i', candidate, 'forward-upgrade')
        require(not installed(old_code) and installed(new_code), 'forward_upgrade_registration_did_not_replace_old')
        result['installedPrograms'] = verify_installed_payload(producer, desktop)
        result['native'] = active_receipt(desktop)
        ctl('daemon', 'start')
        try:
            require(FIXTURE_NAME in ctl('config', 'show', FIXTURE_ID), 'previous_configuration_not_readable')
        finally:
            ctl('daemon', 'stop')
        require(all(sha(CONFIG / name) == digest for name, digest in original.items()),
                'readonly_migration_modified_original_configuration')
        result['legacyConfigurationReadable'] = True

        msi_operation('/x', new_code, 'uninstall')
        require(not installed(old_code) and not installed(new_code), 'product_registration_remained_after_uninstall')
        require(not (INSTALL / 'Sidravia.exe').exists() and not (INSTALL / 'sidraviactl.exe').exists()
                and not (INSTALL / 'sidraviad.exe').exists(), 'owned_program_remained_after_uninstall')
        require(all(sha(CONFIG / name) == digest for name, digest in original.items()),
                'uninstall_changed_user_configuration')
        result['uninstalledPreservingUserData'] = True
    finally:
        if RUNTIME.exists() and (INSTALL / 'sidraviactl.exe').exists():
            ctl('daemon', 'stop')
        for label, code in (('candidate', new_code), ('legacy', old_code)):
            if installed(code):
                msi_operation('/x', code, f'cleanup-{label}')
        result['installerCleanup'] = not installed(old_code) and not installed(new_code) and not RUNTIME.exists()
        require(result['installerCleanup'], 'msi_or_runtime_cleanup_unconfirmed')


def main():
    (composition,) = sys.argv[1:]
    require(composition in ('core', 'gui'), 'unsupported_composition')
    result = {'status': 'failed', 'composition': composition, 'buildId': BUILD}
    try:
        result['host'] = WindowsProcesses().inspect(os.getpid(), Path(sys.executable))
        exercise(composition, result)
        result['status'] = 'passed'
    except Exception as error:
        result['error'] = str(error)
        raise
    finally:
        (EVIDENCE / 'receipt.json').write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')


if __name__ == '__main__':
    main()
