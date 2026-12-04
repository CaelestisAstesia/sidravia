"""Prove the stock x64 portable CLI catalog uses the real Windows user vault."""
import ctypes
from ctypes import wintypes
from contextlib import ExitStack
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import socket
import subprocess
import sys
import time
import zipfile

from verify_distribution import matches_pe, require
from windows_arm64_smoke import WindowsProcesses, wait_runtime

ROOT = Path(__file__).resolve().parent
BUNDLE = ROOT / 'core'
DAEMON_SEGMENT = re.compile(r'sidraviad-\d{4}-\d{2}-\d{2}-\d{6}\.log')
BUILD = '2466d528fa54a55bd9f49f2e5d4342404d64dbef'
VERSION = '0.7.0-alpha.1'
ZIP_SHA = '8fcd01863fc5f50215ea38c04a5d3680832c9e7ba88db4d157a8cef8345b8306'
IDENTITY = 'fixture-wincred'
PREFIX = 'Sidravia/ConfigurationCredential/'
LOOPBACK = '127.0.0.1'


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


def remove_owned_credential(reference, expected):
    require(credential(reference) == expected.encode('ascii'), 'native_wrong_credential_for_fault')
    delete = ctypes.WinDLL('advapi32', use_last_error=True).CredDeleteW
    delete.argtypes = (wintypes.LPCWSTR, wintypes.DWORD, wintypes.DWORD)
    delete.restype = wintypes.BOOL
    require(delete(PREFIX + reference, 1, 0), 'native_owned_credential_fault_injection_failed')
    require(credential(reference) is None, 'native_credential_still_present_after_fault')


def assert_clean(data, passwords):
    for password in passwords:
        require(password.encode('utf-8') not in data and password.encode('utf-16le') not in data,
                'plaintext_fixture_password_found')


def ctl(*args, passwords, secret=None, expected_exit=0):
    input_bytes = None if secret is None else (secret + '\n').encode('ascii')
    process = subprocess.run([str(BUNDLE / 'sidraviactl.exe'), *args], input=input_bytes,
                             capture_output=True, timeout=25, creationflags=subprocess.CREATE_NO_WINDOW)
    assert_clean(process.stdout, passwords)
    assert_clean(process.stderr, passwords)
    require(process.returncode == expected_exit, f'ctl_{args[0]}_{args[1]}_exit_{process.returncode}')
    return (process.stdout if expected_exit == 0 else process.stderr).decode('utf-8')


def catalog(path, passwords):
    raw = path.read_bytes()
    assert_clean(raw, passwords)
    return json.loads(raw)


def configured(path, passwords, name):
    rows = catalog(path, passwords)['configurations']
    require(len(rows) == 1 and rows[0]['configurationId'] == IDENTITY and rows[0]['displayName'] == name and
            'password' not in rows[0], 'owned_catalog_item_not_keyring_only')
    return rows[0]['credentialReference']


def read_ipc(runtime, method, passwords, *arguments):
    powershell = Path(os.environ['SystemRoot']) / 'System32/WindowsPowerShell/v1.0/powershell.exe'
    result = subprocess.run([str(powershell), '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass',
                             '-File', str(ROOT / 'read-recovery-ipc.ps1'), '-RuntimePath', str(runtime),
                             '-Method', method, *arguments], capture_output=True, timeout=12,
                            creationflags=subprocess.CREATE_NO_WINDOW)
    assert_clean(result.stdout, passwords)
    assert_clean(result.stderr, passwords)
    require(result.returncode == 0, 'wincred_fixture_ipc_observation_failed')
    return json.loads(result.stdout)


def prepare_loopback_profile(port):
    namespace = 'wincred-missing'
    os.environ['SIDRAVIA_NAMESPACE'] = namespace
    directory = BUNDLE / 'namespaces' / namespace
    profiles = directory / 'institution-profiles'
    profiles.mkdir(parents=True)
    profile = json.loads((BUNDLE / 'institution-profiles' / 'jlu.json').read_bytes())
    profile.update(institutionProfileId='wincred-loopback', displayName='WinCred loopback fixture')
    profile.pop('announcement', None)
    protocol = profile['institutionProtocolConfiguration']
    protocol.pop('serverFallbackIPv4', None)
    protocol.update(serverAddress=LOOPBACK, serverPort=port, localPort={'mode': 'system_assigned'})
    (profiles / 'wincred-loopback.json').write_text(json.dumps(profile), encoding='utf-8')
    return directory


def missing_credential(report, run, runtime, path, sink, passwords):
    deadline = time.monotonic() + 12
    while True:
        interfaces = read_ipc(runtime, 'network.interfaces', passwords)['interfaces']
        bindings = [row['interfaceId'] for row in interfaces if any(
            addr['address'] == LOOPBACK and addr['explicitBindable'] for addr in row['ipv4Assignments'])]
        if len(bindings) == 1:
            break
        require(time.monotonic() < deadline, 'explicit_loopback_binding_unavailable')
        time.sleep(.3)
    override = path.parent / 'synthetic-override.json'
    override.write_text(json.dumps({'schemaVersion': 1, 'reportedMAC': '02:00:00:00:00:01'}), encoding='utf-8')
    run('config', 'create', '--id', IDENTITY, '--name', 'Synthetic fixture', '--profile', 'wincred-loopback',
        '--username', 'synthetic-wincred-user', '--password-stdin', '--auto-reconnect=false',
        '--interface-id', bindings[0], '--local-ipv4', LOOPBACK, '--protocol-override-file', str(override),
        secret=passwords[0])
    original = configured(path, passwords, 'Synthetic fixture')
    previous = path.read_bytes()
    remove_owned_credential(original, passwords[0])
    report['nativeOwnedReferenceRemoved'] = True

    # Prove the socket can observe packets before the failed authentication requests.
    sink.settimeout(3)
    marker = b'sidravia-wincred-observer-check'
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as control:
        control.sendto(marker, sink.getsockname())
        packet, peer = sink.recvfrom(2048)
        require(packet == marker and peer[0] == LOOPBACK, 'loopback_observer_self_check_failed')
    message = run('auth', 'start', '--config', IDENTITY, expected_exit=1)
    require('找不到已保存的密码，请重新输入' in message, 'ctl_missing_credential_reentry_indication_missing')
    response = read_ipc(runtime, 'session.startConfiguration', passwords, '-ConfigurationId', IDENTITY)
    require(response.get('ok') is False and response.get('error') ==
            {'code': 'credential_missing', 'message': 'saved credential is missing; enter the password again'},
            'ipc_missing_credential_contract_mismatch')
    require(read_ipc(runtime, 'session.list', passwords)['sessions'] == [],
            'missing_credential_created_session')
    sink.settimeout(.35)
    try:
        sink.recvfrom(2048)
    except TimeoutError:
        pass
    else:
        require(False, 'missing_credential_emitted_udp')
    require(path.read_bytes() == previous and configured(path, passwords, 'Synthetic fixture') == original and
            'Synthetic fixture' in run('config', 'show', IDENTITY),
            'failed_start_changed_saved_configuration')
    report.update(errorCode='credential_missing', reentryIndication=True, savedConfigurationRetained=True,
                  failedStartSessions=0, failedStartDatagrams=0)

    run('config', 'set-password', IDENTITY, '--password-stdin', secret=passwords[1])
    replacement = configured(path, passwords, 'Synthetic fixture')
    require(replacement != original and credential(replacement) == passwords[1].encode('ascii') and
            credential(original) is None, 'explicit_password_reentry_did_not_restore_wincred')
    report['nativePasswordReentryRoundTrip'] = True
    run('config', 'remove', IDENTITY, '--yes')
    document = catalog(path, passwords)
    require(document['configurations'] == [] and not document.get('credentialCleanup') and
            credential(replacement) is None, 'wincred_reentry_cleanup_left_owned_reference')
    report['removedConfigurationAndCredential'] = True


def exercise(report, missing):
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

    def run(*args, secret=None, expected_exit=0):
        return ctl(*args, passwords=passwords, secret=secret, expected_exit=expected_exit)

    def assert_idle():
        require('没有 Session。' in run('auth', 'list'), 'credential_operation_created_session')

    processes = WindowsProcesses()
    handles = ExitStack()
    daemon = None
    runtime_path = None
    try:
        if missing:
            sink = handles.enter_context(socket.socket(socket.AF_INET, socket.SOCK_DGRAM))
            sink.bind((LOOPBACK, 0))
            directory = prepare_loopback_profile(sink.getsockname()[1])
            config_path, runtime_path = directory / 'configurations-v5.json', directory / 'runtime.json'
            logs = directory / 'logs'
        else:
            config_path, runtime_path = BUNDLE / 'config/configurations-v5.json', BUNDLE / 'runtime/runtime.json'
            logs = BUNDLE / 'logs'
        run('daemon', 'start')
        runtime = wait_runtime(runtime_path, None)
        daemon = handles.enter_context(processes.process_handle(runtime['pid'], synchronized=True))
        require((runtime['productVersion'], runtime['buildId']) == (VERSION, BUILD),
                'live_original_core_daemon_identity_mismatch')
        status = run('daemon', 'status')
        require(all(item in status for item in ('（running）', VERSION, BUILD, f'PID：{runtime["pid"]}')),
                'live_original_core_daemon_status_mismatch')
        assert_idle()
        if missing:
            missing_credential(report, run, runtime_path, config_path, sink, passwords)
        else:
            credential_lifecycle(report, run, config_path, passwords, assert_idle)
        assert_idle()
        report['activeSessions'] = 0
    finally:
        with handles:
            if runtime_path is not None and runtime_path.exists():
                run('daemon', 'stop')
            if daemon is not None:
                require(processes.wait(daemon, 15000) == 0, 'portable_daemon_exit_unconfirmed')
                report['daemonProcessExited'] = True

    require(not runtime_path.exists(), 'portable_runtime_record_remained_after_exit')
    report['runtimeRecordRemoved'] = True
    segments = [path for path in logs.iterdir() if DAEMON_SEGMENT.fullmatch(path.name) and
                path.is_file() and path.stat().st_size > 0] if logs.is_dir() else []
    require(segments, 'portable_dated_daemon_log_missing')
    report['daemonLogSegments'] = len(segments)
    examined = 0
    # Check the entire portable payload and its runtime-generated data.
    for path in BUNDLE.rglob('*'):
        if path.is_file():
            assert_clean(path.read_bytes(), passwords)
            examined += 1
    report.update(plaintextFiles=0, scannedFiles=examined, daemonStopped=True)


def credential_lifecycle(report, run, config_path, passwords, assert_idle):
    run('config', 'create', '--id', IDENTITY, '--name', 'Synthetic fixture', '--profile', 'jlu',
        '--username', 'synthetic-wincred-user', '--password-stdin', secret=passwords[0])
    original = configured(config_path, passwords, 'Synthetic fixture')
    require(credential(original) == passwords[0].encode('ascii'), 'default_wincred_password_missing')
    report['defaultKeyring'] = True
    assert_idle()

    run('config', 'update', IDENTITY, '--name', 'Edited fixture')
    require(configured(config_path, passwords, 'Edited fixture') == original and
            credential(original) == passwords[0].encode('ascii'), 'metadata_write_changed_credential')
    report['metadataKeptCredential'] = True
    assert_idle()

    run('config', 'set-password', IDENTITY, '--password-stdin', secret=passwords[1])
    replacement = configured(config_path, passwords, 'Edited fixture')
    require(replacement != original and credential(replacement) == passwords[1].encode('ascii') and
            credential(original) is None, 'rotation_did_not_replace_wincred_record')
    report['rotatedAndRemovedOld'] = True
    assert_idle()

    run('config', 'remove', IDENTITY, '--yes')
    document = catalog(config_path, passwords)
    require(document['configurations'] == [] and not document.get('credentialCleanup') and
            credential(original) is None and credential(replacement) is None, 'removal_left_owned_wincred_record')
    report['removedConfigurationAndCredential'] = True


def main():
    report = {'status': 'failed', 'target': 'windows-amd64', 'buildId': BUILD, 'zipSha256': ZIP_SHA}
    try:
        require(sys.argv[1:] in ([], ['missing']), 'unsupported_credential_fixture_mode')
        missing = sys.argv[1:] == ['missing']
        report['phase'] = 'missing-and-reentry' if missing else 'credential-lifecycle'
        exercise(report, missing)
        report['status'] = 'passed'
    except Exception as error:
        report['error'] = str(error)
        raise
    finally:
        (ROOT / 'result' / 'receipt.json').write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')


if __name__ == '__main__':
    main()
