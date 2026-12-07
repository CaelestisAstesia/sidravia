"""Run the two exact, unmodified setup packages in one isolated Windows user profile."""
from contextlib import ExitStack
from pathlib import Path
import ctypes
from ctypes import wintypes
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import time
import uuid

from verify_distribution import require, validate_product_ownership
import windows_arm64_smoke as native
from windows_arm64_smoke import WindowsProcesses, wait_runtime
from recovery_peer import ACCOUNTS, HOST, PASSWORD, observe_peer, start_peer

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
if ARCH == 'amd64':
    native.ARM64 = 0x8664
OLD_VERSION = '0.7.0-alpha.1'
OLD_SHA = '38726f12311dd9386acf4a23ea84e64d674cffdbc656196854676b7321fb1212'
VERSION = '0.7.0-alpha.2'
MSI_VERSION = '0.7.3'
CANDIDATE_SIZE, CANDIDATE_SHA = {
    'amd64': (36667392, '4b91cc429935ee528e3a5e299d6167c04b99dc044e870421156c4d84b70ae895'),
    'arm64': (33848832, '2974e364dbaf0205d36473835cb35fcf7a8189906ff192bdcd85a187923d6174'),
}[ARCH]
TARGET_BUILD = '2334d6d5079d0d469b97b3d799a618a6e00bb3ef'
SOURCE_BUILD = '2466d528fa54a55bd9f49f2e5d4342404d64dbef'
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


def daemon_creation_time(handle):
    query = ctypes.WinDLL('kernel32', use_last_error=True).GetProcessTimes
    query.argtypes = (wintypes.HANDLE, *([ctypes.POINTER(wintypes.FILETIME)] * 4))
    query.restype = wintypes.BOOL
    creation, exit_time, kernel, user = (wintypes.FILETIME() for _ in range(4))
    if not query(handle, ctypes.byref(creation), ctypes.byref(exit_time), ctypes.byref(kernel), ctypes.byref(user)):
        raise ctypes.WinError(ctypes.get_last_error())
    return (creation.dwHighDateTime << 32) | creation.dwLowDateTime


def wait_managed_worker(cache, processes):
    logs = list(cache.glob('msi-apply-*/worker.log'))
    require(len(logs) <= 1, 'managed_detached_worker_not_unique')
    if not logs:
        return None
    (log,) = logs
    deadline = time.monotonic() + 5
    while True:
        line = next((line for line in log.read_text(encoding='utf-8', errors='replace').splitlines()
                     if 'event=msi_worker_started' in line), '')
        match = re.search(r'\bpid=(\d+)\b', line)
        if match:
            break
        require(time.monotonic() < deadline, 'managed_detached_worker_pid_missing')
        time.sleep(.2)
    pid = int(match[1])
    try:
        with processes.process_handle(pid, synchronized=True) as handle:
            processes.inspect_handle(handle, pid, log.with_name('sidravia-msi-worker.exe'))
            require(processes.wait(handle, 115000) == 0, 'managed_detached_worker_not_exited')
    except OSError as error:
        # An already exited process cannot provide a handle.
        if error.winerror != 87:  # ERROR_INVALID_PARAMETER for a dead PID
            raise
    for name in ('worker.log', 'installation.log', 'cleanup.log'):
        source = log.with_name(name)
        if source.is_file():
            shutil.copyfile(source, EVIDENCE / ('managed-' + name))
    return {'pid': pid, 'exited': True, 'finished': 'event=msi_worker_finished' in log.read_text(encoding='utf-8')}


def confirm_handoff_daemon(processes, handle, runtime, producer, evidence, active):
    pid = runtime['pid']
    version, build = producer['version'], producer['buildId']
    require((runtime['productVersion'], runtime['buildId']) == (version, build),
            'managed_daemon_generation_version_mismatch')
    observed = processes.inspect_handle(handle, pid, INSTALL / 'sidraviad.exe')
    status = ctl('daemon', 'status', evidence=evidence+'-daemon-status')
    require(all(token in status for token in ('（running）', version, build, f'PID：{pid}', '模式：headless')),
            'managed_daemon_live_ipc_identity_mismatch')
    if active is None:
        require('没有 Session。' in ctl('auth', 'list', evidence=evidence+'-auth-list'), 'managed_daemon_not_idle')
        observed['activeSessions'] = 0
    else:
        require(('会话模式：multi' in status) == (active['mode'] == 'advanced'), 'managed_daemon_session_mode_mismatch')
    return dict(observed, version=version, buildId=build, creationFileTime=daemon_creation_time(handle))


def read_recovery_ipc(runtime_path, method):
    output = run([str(POWERSHELL), '-NoProfile', '-NonInteractive', '-File', str(ROOT / 'read-recovery-ipc.ps1'),
                  '-RuntimePath', str(runtime_path), '-Method', method], timeout=8)
    return json.loads(output)


def configure_recovery(active):
    namespace = 'release-recovery'
    os.environ['SIDRAVIA_NAMESPACE'] = namespace
    directory = CONFIG / 'namespaces' / namespace
    profiles = directory / 'institution-profiles'
    profiles.mkdir(parents=True)
    profile = json.loads((ROOT / 'recovery-profile-template.json').read_bytes())
    profile.update(institutionProfileId='windows-release-recovery', displayName='Synthetic release recovery')
    profile.pop('announcement', None)
    protocol = profile['institutionProtocolConfiguration']
    protocol.pop('serverFallbackIPv4', None)
    protocol.update(serverAddress=HOST, serverPort=active['port'], heartbeatInterval='1s',
                    localPort={'mode': 'system_assigned'})
    (profiles / 'windows-release-recovery.json').write_text(json.dumps(profile), encoding='utf-8')
    return directory / 'runtime.json'


def start_recovery_sessions(runtime_path, active):
    deadline = time.monotonic() + 12
    while True:
        network = read_recovery_ipc(runtime_path, 'network.interfaces')
        bindings = [row['interfaceId'] for row in network['interfaces'] if any(
            item['address'] == HOST and item['explicitBindable'] and not item['automaticCandidate']
            for item in row['ipv4Assignments'])]
        if len(bindings) == 1:
            break
        require(time.monotonic() < deadline, 'managed_windows_explicit_loopback_binding_unavailable')
        time.sleep(.3)
    (binding,) = bindings
    active['binding'] = binding
    for identity in active['ids']:
        username, mac = ACCOUNTS[identity]
        override = runtime_path.parent / f'{identity}-override.json'
        override.write_text(json.dumps({'schemaVersion': 1, 'reportedMAC': mac}), encoding='utf-8')
        ctl('config', 'create', '--id', identity, '--name', 'Fixture', '--profile', 'windows-release-recovery',
            '--username', username, '--password-stdin', '--password-storage', 'plaintext', '--allow-insecure-storage',
            '--auto-reconnect=false', '--interface-id', binding, '--local-ipv4', HOST,
            '--protocol-override-file', override, secret=(PASSWORD+'\n').encode(),
            evidence=f'managed-{identity}-config')
        ctl('auth', 'start', '--config', identity, evidence=f'managed-{identity}-start')


def wait_recovery_sessions(runtime_path, active, result, stage):
    deadline = time.monotonic() + 24
    while True:
        sessions = read_recovery_ipc(runtime_path, 'session.list')['sessions']
        # Preserve only synthetic IDs and machine states when the deadline fails.
        result[stage+'ObservedStates'] = [
            dict(configurationId=row.get('configurationId'), state=row['state'],
                 reason=(row.get('stateReason') or {}).get('code'),
                 failure=(row.get('lastAuthenticationFailure') or {}).get('code'))
            for row in sessions]
        if (len(sessions) == len(active['ids']) and
                set(row.get('configurationId') for row in sessions) == set(active['ids']) and
                all(row['state'] == 'authenticated' and row.get('protocolSocket', {}).get('state') == 'open'
                    for row in sessions)):
            break
        require(time.monotonic() < deadline, 'managed_recovery_authenticated_session_deadline:'+stage)
        time.sleep(.3)
    observed = []
    for row in sessions:
        binding = row['selectedNetworkBinding']
        socket = row['protocolSocket']
        local, remote = socket['localEndpoint'], socket['remoteEndpoint']
        require((binding['interfaceId'], binding['localIpv4Address'], local['address'],
                 remote['address'], remote['port']) == (active['binding'], HOST, HOST, HOST, active['port']) and
                0 < local['port'] < 65536, 'managed_recovery_socket_not_isolated_loopback')
        observed.append(dict(configurationId=row['configurationId'], sessionId=row['sessionId'],
                             localPort=local['port'], peerPort=remote['port']))
    require(len({item['localPort'] for item in observed}) == len(observed), 'managed_recovery_udp_ports_not_distinct')
    return observed


def managed_handoff(result, source, target, source_code, target_code, candidate, cache, runtime_path, active=None):
    processes = WindowsProcesses()
    args = ['daemon', 'start']
    if active and active['mode'] == 'advanced':
        args.append('--multi-session')
    ctl(*args, evidence='managed-source-daemon-start')
    old = wait_runtime(runtime_path, None)
    with processes.process_handle(old['pid'], synchronized=True) as old_process:
        result['sourceDaemon'] = confirm_handoff_daemon(processes, old_process, old, source,
                                                        'managed-source', active)
        if active:
            start_recovery_sessions(runtime_path, active)
            result['preUpdateSessions'] = wait_recovery_sessions(runtime_path, active, result, 'before')
            before_logins = observe_peer(active['trace'], active['ids'])
            require(all(count >= 1 for count in before_logins.values()), 'managed_peer_source_login_missing')
            active['evidence']['beforeUpdateLogins'] = before_logins
        result['handoffCleanupSafe'] = False
        apply = None
        try:
            apply = json.loads(ctl('update', 'apply', '--channel', 'preview', '--candidate', candidate['id'],
                                   '--confirm', evidence='managed-apply', timeout=45))
        finally:
            result['worker'] = wait_managed_worker(cache, processes)
            result['handoffCleanupSafe'] = (result['worker'] is not None or
                                            apply is not None and apply['code'] != 'handed_over')
        require(apply['ok'] and apply['code'] == 'handed_over', 'managed_application_handoff_not_observed')
        require(result['worker'] and result['worker']['finished'], 'managed_detached_worker_completion_missing')
        require(processes.wait(old_process, 0) == 0, 'managed_source_daemon_still_running')

    # The stock updater cannot open a journal signed by the fixture publisher.
    # Read the raw entry for test assertions, without exporting its token or SID.
    journal_path = RUNTIME.parent / 'updates' / 'msi-outcome.json'
    journal = json.loads(journal_path.read_bytes())
    outcome = journal['outcome']
    result['installation'] = {key: outcome[key] for key in
                              ('state', 'targetVersion', 'applicationRecovery', 'exitCode', 'restartPid')}
    members = outcome.get('sessionRecovery', [])
    result['installation']['sessionRecoveryCount'] = len(members)
    expected_members = set(active['ids']) if active else set()
    require((outcome['state'], outcome['targetVersion'], outcome['applicationRecovery'], outcome['exitCode'],
             len(members)) == ('completed', VERSION, 'confirmed', 0, len(expected_members)) and
            {row['configurationId'] for row in members} == expected_members and
            all(row['dispatch'] == 'accepted' and row['authentication'] == 'authenticated' for row in members) and
            (journal['candidate']['id'], journal['candidate']['sha256']) == (candidate['id'], CANDIDATE_SHA) and
            journal['Old'] == {'code': source_code, 'version': source['productVersion']} and
            journal['Target'] == {'code': target_code, 'version': target['productVersion']},
            'managed_installation_journal_mismatch')
    require((product_state(source_code), product_state(target_code)) == (-1, 5), 'managed_stock_registration_mismatch')
    result['targetOwned'], result['targetOmittedDesktop'] = verify_installed_payload(target, False)
    current = wait_runtime(runtime_path, None)
    with processes.process_handle(current['pid'], synchronized=True) as process:
        result['targetDaemon'] = confirm_handoff_daemon(processes, process, current, target, 'managed-target', active)
    if active:
        recovered = wait_recovery_sessions(runtime_path, active, result, 'after')
        require({row['configurationId']: row['sessionId'] for row in recovered} ==
                {row['configurationId']: row['sessionId'] for row in members}, 'managed_recovery_journal_sessions_mismatch')
        after_logins = observe_peer(active['trace'], active['ids'])
        require(all(after_logins[key] > before_logins[key] for key in expected_members),
                'managed_peer_post_update_login_missing')
        active['evidence']['afterUpdateLogins'] = after_logins
        result['recoveredSessions'] = recovered
    require(current['pid'] == outcome['restartPid'] and current['pid'] != old['pid'] and
            result['targetDaemon']['creationFileTime'] > result['sourceDaemon']['creationFileTime'],
            'managed_target_daemon_generation_unchanged')
    stock = json.loads(ctl('update', 'status', '--channel', 'preview', evidence='public-update-status'))
    require(stock['ok'], 'published_release_journal_not_readable')
    result['publicStatusVerified'] = True


def public_recovery(result):
    stock_target, target = candidate_package()
    old = FIXTURES / 'legacy.msi'
    require(sha(old) == OLD_SHA, 'public_source_asset_sha256_mismatch')
    source = {'version': OLD_VERSION, 'productVersion': '0.7.2', 'buildId': SOURCE_BUILD, 'sha256': OLD_SHA}
    source_code, target_code = product_code(old), product_code(stock_target)
    require(source_code != target_code and not installed(source_code) and
            not installed(target_code) and not INSTALL.exists(), 'update_fixture_not_empty')
    result.update(source=source, target=target)
    runtime_path = RUNTIME
    try:
        run([str(MSIEXEC), '/i', str(old), '/qn', '/norestart', 'SIDRAVIACOREONLY=1',
             '/L*V', str(EVIDENCE / 'first-install.msi.log')], timeout=75)
        require(installed(source_code) and not (INSTALL / 'Sidravia.exe').exists(), 'source_core_not_installed')
        version = json.loads(ctl('update', 'version', evidence='managed-version'))
        require(version['ok'] and version['result'] == {'buildId': SOURCE_BUILD, 'productVersion': OLD_VERSION},
                'source_live_identity_mismatch')
        discovery = json.loads(ctl('update', 'check', '--channel', 'preview', evidence='managed-check', timeout=45))
        check = discovery['result']['check']
        candidate = check['candidate']
        require(discovery['ok'] and check['state'] == 'available' and candidate['canApply'] is True and
                (candidate['version'], candidate['name'], candidate['size'], candidate['sha256']) ==
                (VERSION, stock_target.name, target['size'], CANDIDATE_SHA), 'published_candidate_mismatch')
        result['check'] = discovery
        downloaded = json.loads(ctl('update', 'download', '--channel', 'preview', '--candidate', candidate['id'],
                                    evidence='managed-download', timeout=95))
        path = Path(downloaded['result']['downloaded'])
        require(downloaded['ok'] and path.resolve().is_relative_to(Path(os.environ['LOCALAPPDATA']).resolve()) and
                path.stat().st_size == target['size'] and sha(path) == CANDIDATE_SHA, 'downloaded_msi_byte_mismatch')
        result['downloadSha256'] = sha(path)
        with start_peer('ordinary') as (port, trace, ids, proof):
            result['peer'] = proof
            active = {'mode': 'ordinary', 'port': port, 'trace': trace, 'ids': ids, 'evidence': proof}
            runtime_path = configure_recovery(active)
            managed_handoff(result, source, target, source_code, target_code, candidate, path.parent.parent,
                            runtime_path, active)
    finally:
        if result.get('handoffCleanupSafe') is False:
            result['installerCleanup'] = False
        else:
            if runtime_path.exists() and (INSTALL / 'sidraviactl.exe').exists():
                ctl('daemon', 'stop', evidence='public-daemon-stop')
            for label, code in (('target', target_code), ('source', source_code)):
                if installed(code):
                    msi_operation('/x', code, 'cleanup-'+label)
            result['installerCleanup'] = not installed(source_code) and not installed(target_code) and not runtime_path.exists()
            require(result['installerCleanup'], 'public_update_fixture_cleanup_unconfirmed')


def main():
    composition, *options = sys.argv[1:]
    (mode,) = options
    require((ARCH, composition, mode) in (('arm64', 'gui', 'first-install'), ('amd64', 'core', 'public-recovery')),
            'unsupported_native_case')
    result = {'status': 'failed', 'composition': composition, 'buildId': TARGET_BUILD, 'phase': mode}
    try:
        result['host'] = WindowsProcesses().inspect(os.getpid(), Path(sys.executable))
        if mode == 'public-recovery':
            public_recovery(result)
        else:
            exercise(composition, result)
        result['status'] = 'passed'
    except Exception as error:
        result['error'] = str(error)
        raise
    finally:
        (EVIDENCE / 'receipt.json').write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')


if __name__ == '__main__':
    main()
