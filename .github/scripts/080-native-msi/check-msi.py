"""Run the exact ARM64 GUI MSI in one isolated ordinary-user profile."""
from contextlib import ExitStack
from pathlib import Path
import ctypes
from ctypes import wintypes
import hashlib
import json
import os
import re
import subprocess
import sys

from verify_distribution import require, validate_product_ownership
from windows_arm64_smoke import WindowsProcesses, wait_runtime

ROOT = Path(__file__).resolve().parent
FIXTURES = ROOT / 'fixtures'
EVIDENCE = ROOT / 'result'
INSTALL = Path(os.environ['LOCALAPPDATA']) / 'Programs' / 'Sidravia'
CONFIG = Path(os.environ['APPDATA']) / 'Sidravia'
RUNTIME = Path(os.environ['LOCALAPPDATA']) / 'Sidravia' / 'runtime.json'
SYSTEM = Path(os.environ['SystemRoot']) / 'System32'
MSIEXEC = SYSTEM / 'msiexec.exe'
POWERSHELL = SYSTEM / 'WindowsPowerShell' / 'v1.0' / 'powershell.exe'
ARCH = {'ARM64': 'arm64', 'AMD64': 'amd64'}[os.environ['PROCESSOR_ARCHITECTURE']]
VERSION = '0.8.0-alpha.1'
TARGET_BUILD = '8b85d249d229cf144f3bfb75418cf9329f5c3f7f'
LOCK = json.loads((FIXTURES / 'source-lock.json').read_text(encoding='utf-8-sig'))
MSI_VERSION = LOCK['productVersion']
CANDIDATE_SIZE, CANDIDATE_SHA = LOCK['size'], LOCK['sha256']
FIXTURE_NAME = 'ARM64 offline fixture'
FIXTURE_ID = 'arm64-release-fixture'


def sha(path):
    with path.open('rb') as file:
        return hashlib.file_digest(file, 'sha256').hexdigest()


def run(argv, *, timeout=35, input=None, evidence=None, expected_exit=0):
    completed = subprocess.run(argv, input=input, timeout=timeout, capture_output=True)
    if evidence:
        (EVIDENCE / (evidence + '.stdout')).write_bytes(completed.stdout)
        (EVIDENCE / (evidence + '.stderr')).write_bytes(completed.stderr)
    require(completed.returncode == expected_exit, f'{Path(argv[0]).name}_exit_{completed.returncode}')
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


def product_state(code):
    query = ctypes.WinDLL('msi', use_last_error=True).MsiQueryProductStateW
    query.argtypes = (wintypes.LPCWSTR,)
    query.restype = ctypes.c_int
    return query(code)


def installed(code):
    return product_state(code) == 5  # INSTALLSTATE_DEFAULT: installed for this user.


def msi_operation(option, target, name):
    run([str(MSIEXEC), option, str(target), '/qn', '/norestart',
         '/L*V', str(EVIDENCE / f'{name}.msi.log'), 'SidraviaLaunchAfterInstall=0'], timeout=60)


def ctl(*arguments, secret=None, evidence=None, expected_exit=0, timeout=25):
    return run([str(INSTALL / 'sidraviactl.exe'), *arguments], timeout=timeout, input=secret,
               evidence=evidence, expected_exit=expected_exit)


def active_receipt(desktop):
    mode = 'desktop' if desktop else 'headless'
    processes = WindowsProcesses()
    daemon_exe = INSTALL / 'sidraviad.exe'
    gui_exe = INSTALL / 'Sidravia.exe'
    child = None
    daemon_handle = None
    with ExitStack() as handles:
        try:
            if desktop:
                child = subprocess.Popen([str(gui_exe), '--skip-auto-login', '--start-visible'],
                                         cwd=INSTALL, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL)
                gui = processes.inspect(child.pid, gui_exe)
            else:
                gui = None
                ctl('daemon', 'start')
            runtime = wait_runtime(RUNTIME, child)
            require(runtime.get('buildId') == TARGET_BUILD and runtime.get('productVersion') == VERSION,
                    'installed_daemon_runtime_identity_mismatch')
            if desktop:
                daemon_handle = handles.enter_context(processes.process_handle(runtime['pid'], synchronized=True))
                daemon = processes.inspect_handle(daemon_handle, runtime['pid'], daemon_exe)
            else:
                daemon = processes.inspect(runtime['pid'], daemon_exe)
            require(all(token in ctl('daemon', 'status') for token in (mode, VERSION, TARGET_BUILD)),
                    'installed_ipc_identity_mismatch')
            check = json.loads(ctl('update', 'version'))
            require(check['ok'] and check['result']['buildId'] == TARGET_BUILD and
                    check['result']['productVersion'] == VERSION, 'installed_ctl_identity_mismatch')
            return dict(mode=mode, daemon=daemon, gui=gui, version=VERSION, buildId=TARGET_BUILD)
        finally:
            if child is not None and child.poll() is None:
                child.terminate()
                child.wait(timeout=12)
            if daemon_handle is not None:
                processes.wait_for_exit(daemon_handle)
            if not desktop:
                ctl('daemon', 'stop')
            require(not RUNTIME.exists(), 'daemon_remained_after_owner_stop')


def verify_installed_payload(producer, desktop):
    index = INSTALL / 'sidravia-files.json'
    require(sha(index) == producer['filesSha256'], 'installed_index_does_not_match_exact_msi_receipt')
    ownership = json.loads(index.read_bytes())
    validate_product_ownership(ownership)
    require((ownership['os'], ownership['arch'], ownership['buildId'], ownership['version'], ownership['payloadKind']) ==
            ('windows', ARCH, producer['buildId'], producer['version'], 'gui'), 'installed_ownership_identity_mismatch')
    desktop_files = set(ownership['desktopFiles'])
    installed = []
    omitted = []
    for row in ownership['files']:
        name = row['path']
        installed_path = INSTALL / name
        if name in desktop_files and not desktop:
            require(not installed_path.exists(), f'optional_desktop_file_installed:{name}')
            omitted.append(name)
        else:
            require((installed_path.stat().st_size, sha(installed_path)) == (row['size'], row['sha256']),
                    f'installed_owned_file_mismatch:{name}')
            installed.append(name)
    return installed + [index.name], omitted


def user_data_hashes():
    return {path.relative_to(CONFIG).as_posix(): sha(path) for path in sorted(CONFIG.rglob('*')) if path.is_file()}


def verify_candidate(candidate, producer):
    require(candidate.stat().st_size == CANDIDATE_SIZE and sha(candidate) == CANDIDATE_SHA,
            'candidate_msi_pinned_size_or_sha256_mismatch')
    require((producer['schemaVersion'], producer['version'], producer['productVersion'],
             producer['target'], producer['buildId'], producer['name'],
             producer['size'], producer['sha256']) ==
            (1, VERSION, MSI_VERSION, f'windows-{ARCH}', TARGET_BUILD, candidate.name,
             candidate.stat().st_size, CANDIDATE_SHA), 'candidate_producer_identity_mismatch')
    require(re.fullmatch(r'[0-9a-f]{64}', producer['filesSha256']), 'candidate_producer_file_index_digest_invalid')


def candidate_package():
    package = FIXTURES / f'sidravia-v{VERSION}-windows-{ARCH}-setup.msi'
    producer = json.loads(package.with_suffix('.msi.json').read_bytes())
    verify_candidate(package, producer)
    return package, producer


def exercise(composition, result):
    desktop = composition == 'gui'
    candidate, producer = candidate_package()
    code = product_code(candidate)
    require(not installed(code) and not INSTALL.exists(), 'installer_fixture_not_empty')
    result['package'] = producer
    try:
        arguments = [] if desktop else ['SIDRAVIACOREONLY=1']
        run([str(MSIEXEC), '/i', str(candidate), '/qn', '/norestart', *arguments,
             '/L*V', str(EVIDENCE / 'first-install.msi.log')], timeout=75)
        require(installed(code) and (INSTALL / 'Sidravia.exe').exists() == desktop,
                'first_install_registration_or_feature_mismatch')
        owned, omitted = verify_installed_payload(producer, desktop)
        result['native'] = active_receipt(desktop)
        ctl('daemon', 'start')
        try:
            ctl('config', 'create', '--id', FIXTURE_ID, '--name', FIXTURE_NAME, '--profile', 'jlu',
                '--username', 'fixture-account', '--password-stdin', '--password-storage', 'plaintext',
                '--allow-insecure-storage', secret=b'fixture-only-password\n')
        finally:
            ctl('daemon', 'stop')
        before = user_data_hashes()
        require(before, 'no_user_data_to_verify')
        msi_operation('/x', code, 'uninstall')
        require(not installed(code) and not any((INSTALL / name).exists() for name in owned + omitted),
                'product_remained_after_uninstall')
        require(before == user_data_hashes(), 'uninstall_changed_user_data')
        result['uninstalledPreservingUserData'] = True
    finally:
        if RUNTIME.exists() and (INSTALL / 'sidraviactl.exe').exists():
            ctl('daemon', 'stop')
        if installed(code):
            msi_operation('/x', code, 'cleanup-candidate')
        result['installerCleanup'] = not installed(code) and not RUNTIME.exists()
        require(result['installerCleanup'], 'msi_or_runtime_cleanup_unconfirmed')


def main():
    composition, *options = sys.argv[1:]
    (mode,) = options
    require((ARCH, composition, mode) == ('arm64', 'gui', 'first-install'),
            'unsupported_native_case')
    result = {'status': 'failed', 'composition': composition, 'buildId': TARGET_BUILD, 'phase': mode}
    try:
        result['host'] = WindowsProcesses().inspect(os.getpid(), Path(sys.executable))
        result['source'] = LOCK
        exercise(composition, result)
        result['status'] = 'passed'
    except Exception as error:
        result['error'] = str(error)
        raise
    finally:
        (EVIDENCE / 'receipt.json').write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')


if __name__ == '__main__':
    main()
