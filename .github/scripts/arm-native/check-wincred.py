"""Prove the stock x64 portable CLI catalog uses the real Windows user vault."""
import ctypes
from ctypes import wintypes
from contextlib import ExitStack
import hashlib
import json
from pathlib import Path
import re
import secrets
import subprocess
import zipfile

from verify_distribution import matches_pe, require
from windows_arm64_smoke import WindowsProcesses, wait_runtime

ROOT = Path(__file__).resolve().parent
BUNDLE = ROOT / 'core'
CATALOG = BUNDLE / 'config' / 'configurations-v5.json'
RUNTIME = BUNDLE / 'runtime' / 'runtime.json'
LOGS = BUNDLE / 'logs'
DAEMON_SEGMENT = re.compile(r'sidraviad-\d{4}-\d{2}-\d{2}-\d{6}\.log')
BUILD = 'ff3f94ffcb8aeeebc9403d17cf880d49669d6389'
VERSION = '0.7.0-alpha.1'
ZIP_SHA = 'b99fe2c09e42f648e77b783d26fc9303c1eee581545461979ec2f23da8b74650'
IDENTITY = 'fixture-wincred'
PREFIX = 'Sidravia/ConfigurationCredential/'


class CredentialW(ctypes.Structure):
    _fields_ = [
        ('flags', wintypes.DWORD), ('type', wintypes.DWORD), ('targetName', wintypes.LPWSTR),
        ('comment', wintypes.LPWSTR), ('written', wintypes.FILETIME), ('blobSize', wintypes.DWORD),
        ('blob', ctypes.c_void_p), ('persist', wintypes.DWORD), ('attributesCount', wintypes.DWORD),
        ('attributes', ctypes.c_void_p), ('targetAlias', wintypes.LPWSTR), ('userName', wintypes.LPWSTR),
    ]


def credential(reference):
    require(re.fullmatch('[0-9a-f]{32}', reference), 'credential_reference_invalid')
    advapi = ctypes.WinDLL('advapi32', use_last_error=True)
    credential_pointer = ctypes.POINTER(CredentialW)
    read = advapi.CredReadW
    read.argtypes = (wintypes.LPCWSTR, wintypes.DWORD, wintypes.DWORD, ctypes.POINTER(credential_pointer))
    read.restype = wintypes.BOOL
    free = advapi.CredFree
    free.argtypes = (ctypes.c_void_p,)
    free.restype = None
    pointer = credential_pointer()
    if not read(PREFIX + reference, 1, 0, ctypes.byref(pointer)):  # CRED_TYPE_GENERIC
        code = ctypes.get_last_error()
        require(code == 1168, f'wincred_read_failed_{code}')  # ERROR_NOT_FOUND
        return None
    try:
        row = pointer.contents
        require(row.type == 1 and row.persist == 2 and row.targetName == PREFIX + reference and
                0 < row.blobSize <= 2048, 'wincred_native_record_invalid')
        return ctypes.string_at(row.blob, row.blobSize)
    finally:
        free(pointer)


def assert_clean(data, passwords):
    for password in passwords:
        require(password.encode('utf-8') not in data and password.encode('utf-16le') not in data,
                'plaintext_fixture_password_found')


def ctl(*args, passwords, secret=None):
    input_bytes = None if secret is None else (secret + '\n').encode('ascii')
    process = subprocess.run([str(BUNDLE / 'sidraviactl.exe'), *args], input=input_bytes,
                             capture_output=True, timeout=25, creationflags=subprocess.CREATE_NO_WINDOW)
    assert_clean(process.stdout, passwords)
    assert_clean(process.stderr, passwords)
    require(process.returncode == 0, f'ctl_{args[0]}_{args[1]}_exit_{process.returncode}')
    return process.stdout.decode('utf-8')


def catalog(passwords):
    raw = CATALOG.read_bytes()
    assert_clean(raw, passwords)
    return json.loads(raw)


def configured(passwords, name):
    rows = catalog(passwords)['configurations']
    require(len(rows) == 1 and rows[0]['configurationId'] == IDENTITY and rows[0]['displayName'] == name and
            'password' not in rows[0], 'owned_catalog_item_not_keyring_only')
    return rows[0]['credentialReference']


def exercise(report):
    archive = ROOT / 'fixtures' / f'sidravia-v{VERSION}-windows-amd64-core-portable.zip'
    with archive.open('rb') as file:
        require(archive.stat().st_size == 10865213 and hashlib.file_digest(file, 'sha256').hexdigest() == ZIP_SHA,
                'original_core_zip_mismatch')
    with zipfile.ZipFile(archive) as zipped:
        zipped.extractall(BUNDLE)
    build = (BUNDLE / 'BUILD-INFO.txt').read_text(encoding='utf-8').splitlines()
    require({f'ProductVersion: {VERSION}', f'BuildID: {BUILD}', 'Target: windows-amd64'} <= set(build) and
            (BUNDLE / 'sidravia.layout').read_bytes() == b'sidravia-layout-v1 portable core\n' and
            not (BUNDLE / 'Sidravia.exe').exists() and not (BUNDLE / 'sidraviaupdater.exe').exists(),
            'original_core_layout_mismatch')
    for name in ('sidraviactl.exe', 'sidraviad.exe'):
        require(matches_pe((BUNDLE / name).read_bytes(), 'amd64'), 'original_core_executable_architecture_mismatch')
    passwords = ('fixture-' + secrets.token_hex(16), 'fixture-' + secrets.token_hex(16))

    def run(*args, secret=None):
        return ctl(*args, passwords=passwords, secret=secret)

    def assert_idle():
        require('没有 Session。' in run('auth', 'list'), 'credential_operation_created_session')

    processes = WindowsProcesses()
    handles = ExitStack()
    daemon = None
    run('daemon', 'start')
    try:
        runtime = wait_runtime(RUNTIME, None)
        daemon = handles.enter_context(processes.process_handle(runtime['pid'], synchronized=True))
        require((runtime['productVersion'], runtime['buildId']) == (VERSION, BUILD),
                'live_original_core_daemon_identity_mismatch')
        status = run('daemon', 'status')
        require(all(item in status for item in ('（running）', VERSION, BUILD, f'PID：{runtime["pid"]}')),
                'live_original_core_daemon_status_mismatch')
        assert_idle()
        run('config', 'create', '--id', IDENTITY, '--name', 'Synthetic fixture', '--profile', 'jlu',
            '--username', 'synthetic-wincred-user', '--password-stdin', secret=passwords[0])
        original = configured(passwords, 'Synthetic fixture')
        require(credential(original) == passwords[0].encode('ascii'), 'default_wincred_password_missing')
        report['defaultKeyring'] = True
        assert_idle()

        run('config', 'update', IDENTITY, '--name', 'Edited fixture')
        require(configured(passwords, 'Edited fixture') == original and
                credential(original) == passwords[0].encode('ascii'), 'metadata_write_changed_credential')
        report['metadataKeptCredential'] = True
        assert_idle()

        run('config', 'set-password', IDENTITY, '--password-stdin', secret=passwords[1])
        replacement = configured(passwords, 'Edited fixture')
        require(replacement != original and credential(replacement) == passwords[1].encode('ascii') and
                credential(original) is None, 'rotation_did_not_replace_wincred_record')
        report['rotatedAndRemovedOld'] = True
        assert_idle()

        run('config', 'remove', IDENTITY, '--yes')
        document = catalog(passwords)
        require(document['configurations'] == [] and not document.get('credentialCleanup') and
                credential(original) is None and credential(replacement) is None, 'removal_left_owned_wincred_record')
        report['removedConfigurationAndCredential'] = True
        assert_idle()
        report['activeSessions'] = 0
    finally:
        with handles:
            run('daemon', 'stop')
            if daemon is not None:
                require(processes.wait(daemon, 15000) == 0, 'portable_daemon_exit_unconfirmed')
                report['daemonProcessExited'] = True

    require(not RUNTIME.exists(), 'portable_runtime_record_remained_after_exit')
    report['runtimeRecordRemoved'] = True
    segments = [path for path in LOGS.iterdir() if DAEMON_SEGMENT.fullmatch(path.name) and
                path.is_file() and path.stat().st_size > 0] if LOGS.is_dir() else []
    require(segments, 'portable_dated_daemon_log_missing')
    report['daemonLogSegments'] = len(segments)
    examined = 0
    # Check the entire portable payload and its runtime-generated data. CLI
    # captures are also checked at each step without publishing the captures.
    for path in BUNDLE.rglob('*'):
        if path.is_file():
            assert_clean(path.read_bytes(), passwords)
            examined += 1
    report.update(plaintextFiles=0, scannedFiles=examined, daemonStopped=True)


def main():
    report = {'status': 'failed', 'target': 'windows-amd64', 'buildId': BUILD, 'zipSha256': ZIP_SHA}
    try:
        exercise(report)
        report['status'] = 'passed'
    except Exception as error:
        report['error'] = str(error)
        raise
    finally:
        (ROOT / 'result' / 'receipt.json').write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')


if __name__ == '__main__':
    main()
