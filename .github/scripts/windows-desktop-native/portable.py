"""Verify the exact portable Release payload in the job's existing Windows token."""

import argparse
import ctypes as ct
from ctypes import wintypes as wt
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
import uuid

sys.path.insert(0, str(Path('tools/developer').resolve()))
from windows_arm64_smoke import WindowsProcesses, wait_runtime


def require(condition, label):
    if not condition:
        raise RuntimeError(label)


def until(check, label, seconds=15):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        value = check()
        if value:
            return value
        time.sleep(.1)
    raise RuntimeError(label)


def creation_time(handle):
    query = ct.windll.kernel32.GetProcessTimes
    query.argtypes = [wt.HANDLE] + [ct.POINTER(wt.FILETIME)] * 4
    query.restype = wt.BOOL
    starts = [wt.FILETIME() for _ in range(4)]
    require(query(handle, *(ct.byref(value) for value in starts)), 'query_creation_time')
    start = starts[0]
    return (start.dwHighDateTime << 32) | start.dwLowDateTime


class WindowsDesktop:
    def __init__(self):
        user = ct.windll.user32
        self.enumerate = user.EnumWindows
        self.callback = ct.WINFUNCTYPE(wt.BOOL, wt.HWND, wt.LPARAM)
        self.enumerate.argtypes = (self.callback, wt.LPARAM)
        self.owner = user.GetWindowThreadProcessId
        self.owner.argtypes = (wt.HWND, ct.POINTER(wt.DWORD))
        self.class_name = user.GetClassNameW
        self.class_name.argtypes = (wt.HWND, wt.LPWSTR, ct.c_int)
        self.is_window = user.IsWindow
        self.is_window.argtypes = (wt.HWND,)
        self.visible = user.IsWindowVisible
        self.visible.argtypes = (wt.HWND,)
        self.post = user.PostMessageW
        self.post.argtypes = (wt.HWND, wt.UINT, wt.WPARAM, wt.LPARAM)
        user.GetShellWindow.restype = wt.HWND
        self.shell = bool(user.GetShellWindow())
        user.OpenInputDesktop.argtypes = (wt.DWORD, wt.BOOL, wt.DWORD)
        user.OpenInputDesktop.restype = wt.HANDLE
        user.CloseDesktop.argtypes = (wt.HANDLE,)
        desktop = user.OpenInputDesktop(0, False, 0x0001)
        self.input_desktop = bool(desktop)
        if desktop:
            user.CloseDesktop(desktop)

    def window(self, pid, class_name):
        matching = []

        @self.callback
        def visit(hwnd, _):
            owner = wt.DWORD()
            self.owner(hwnd, ct.byref(owner))
            if owner.value == pid:
                name = ct.create_unicode_buffer(128)
                self.class_name(hwnd, name, len(name))
                if name.value == class_name:
                    matching.append(hwnd)
            return True

        require(self.enumerate(visit, 0), 'enumerate_runner_windows')
        return matching[0] if matching else None


def check_native(processes, handle, image, host):
    machine, architecture = wt.USHORT(), wt.USHORT()
    require(processes.machine(handle, ct.byref(machine), ct.byref(architecture)), 'query_process_machine')
    require(machine.value == 0 and architecture.value == host, 'native_process_architecture')
    name = ct.create_unicode_buffer(32768)
    size = wt.DWORD(len(name))
    require(processes.image(handle, 0, name, ct.byref(size)), 'query_process_image')
    require(os.path.samefile(name.value, image), 'portable_process_image')


def credential_exists(reference):
    require(re.fullmatch('[0-9a-f]{32}', reference), 'synthetic_credential_reference')
    store = ct.WinDLL('advapi32', use_last_error=True)
    read = store.CredReadW
    read.argtypes = (wt.LPCWSTR, wt.DWORD, wt.DWORD, ct.POINTER(ct.c_void_p))
    read.restype = wt.BOOL
    store.CredFree.argtypes = (ct.c_void_p,)
    pointer = ct.c_void_p()
    if read(f'Sidravia/ConfigurationCredential/{reference}', 1, 0, ct.byref(pointer)):
        store.CredFree(pointer)
        return True
    require(ct.get_last_error() == 1168, 'synthetic_credential_lookup')
    return False


def exercise(bundle, host, report):
    candidate = os.environ['SIDRAVIA_CANDIDATE']
    namespace = 'ci-desktop-' + uuid.uuid4().hex[:12]
    state = bundle / 'namespaces' / namespace
    profiles = state / 'institution-profiles'
    profiles.mkdir(parents=True)
    profile = json.loads(Path('internal/connection/profile/data/jlu.json').read_bytes())
    profile['institutionProfileId'] = 'ci-desktop'
    profile['displayName'] = 'Synthetic desktop profile'
    profile.pop('announcement', None)
    profile['institutionProtocolConfiguration'].update(
        serverAddress='127.0.0.1', serverPort=9, localPort={'mode': 'system_assigned'})
    (profiles / 'ci-desktop.json').write_text(json.dumps(profile), encoding='utf-8')

    runtime = state / 'runtime.json'
    ctl = bundle / 'sidraviactl.exe'
    exe = bundle / 'Sidravia.exe'
    daemon = bundle / 'sidraviad.exe'
    env = dict(os.environ, SIDRAVIA_NAMESPACE=namespace)
    processes = WindowsProcesses()
    desktop = WindowsDesktop()
    administrator = bool(ct.windll.shell32.IsUserAnAdmin())
    report['environment'] = {'shell': desktop.shell, 'inputDesktop': desktop.input_desktop,
                             'administratorToken': administrator}
    report['images'] = {}
    for path in (exe, ctl, daemon):
        with path.open('rb') as image:
            report['images'][path.name] = hashlib.file_digest(image, 'sha256').hexdigest()

    def command(args, *, generation=None, data=None):
        child_env = dict(env)
        child_env.pop('SIDRAVIA_DESKTOP_OWNER_START', None)
        if generation is not None:
            child_env['SIDRAVIA_DESKTOP_OWNER_START'] = str(generation)
        return subprocess.run([str(ctl), *args], cwd=bundle, env=child_env, input=data,
                              capture_output=True, timeout=30)

    def reject_owner(args, generation):
        refused = command(args, generation=generation)
        require(refused.returncode == 10 and not refused.stdout, 'invalid_owner_exit')
        require(json.loads(refused.stderr)['error']['code'] == 'invalid_client_identity',
                'invalid_owner_error')

    def launch():
        return subprocess.Popen([str(exe), '--skip-auto-login', '--start-visible'],
                                cwd=bundle, env=env, stdin=subprocess.DEVNULL,
                                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    def synthetic_credentials():
        create = ['config', 'create', '--id', 'desktop-fixture', '--profile', 'ci-desktop',
                  '--username', 'synthetic', '--password-stdin', '--password-storage', 'keyring',
                  '--auto-login=false', '--auto-reconnect=false']
        catalog = state / 'configurations-v5.json'

        def owned_configuration():
            if not catalog.exists():
                return None
            rows = json.loads(catalog.read_bytes())['configurations']
            return next((row for row in rows if row['configurationId'] == 'desktop-fixture'), None)

        try:
            require(command(create, data=b'owned-synthetic-value\n').returncode == 0, 'credential_create')
            row = owned_configuration()
            require(row is not None and 'password' not in row, 'credential_catalog_row')
            require(credential_exists(row['credentialReference']), 'credential_reference')
            require(command(['auth', 'start', '--config', 'desktop-fixture']).returncode == 0,
                    'daemon_reads_credential')
        finally:
            try:
                row = owned_configuration()
                if row is not None:
                    require(command(['config', 'remove', 'desktop-fixture', '--yes']).returncode == 0,
                            'credential_remove')
                    require(not credential_exists(row['credentialReference']), 'credential_still_exists')
            finally:
                if runtime.exists():
                    require(command(['daemon', 'stop']).returncode == 0, 'credential_daemon_stop')
                    until(lambda: not runtime.exists(), 'credential_daemon_runtime_remains')

    report['checks']['trayHideRestore'] = 'pending_no_shell_or_input_desktop'
    for scenario in ('normal', 'tray', 'forced'):
        if scenario == 'tray' and not (desktop.shell and desktop.input_desktop):
            continue
        if scenario == 'normal':
            # Exercise the actual WM_CLOSE → Dart exit coordinator with no active session.
            (state / 'gui-settings.json').write_text(json.dumps({
                'schemaVersion': 3, 'appearanceMode': 'system', 'diagnosticsExpanded': False,
                'closeBehavior': 'exit', 'startHidden': False,
            }), encoding='utf-8')
        else:
            (state / 'gui-settings.json').unlink(missing_ok=True)
        gui = launch()
        exited = False
        try:
            with processes.process_handle(gui.pid, synchronized=True) as gui_handle:
                check_native(processes, gui_handle, exe, host)
                start = creation_time(gui_handle)
                record = wait_runtime(runtime, gui)
                require(record['buildId'] == candidate, 'daemon_candidate_identity')
                with processes.process_handle(record['pid'], synchronized=True) as owner:
                    check_native(processes, owner, daemon, host)
                    bootstrap = ['gui', 'bootstrap', '--owner-pid', str(gui.pid)]
                    ready = command(bootstrap, generation=start)
                    require(ready.returncode == 0, 'exact_gui_owner_reuse')
                    receipt = json.loads(ready.stdout)
                    require(receipt['daemonPid'] == record['pid'] and receipt['mode'] == 'desktop'
                            and receipt['buildId'] == candidate, 'desktop_bootstrap_receipt')
                    reject_owner(bootstrap, start + 1)
                    reject_owner(['gui', 'restart', '--owner-pid', str(gui.pid)], start + 1)
                    require(processes.wait(owner, 0) == 258, 'owner_rejection_stopped_daemon')
                    unchanged = command(bootstrap, generation=start)
                    require(unchanged.returncode == 0 and json.loads(unchanged.stdout)['daemonPid'] == record['pid'],
                            'owner_rejection_changed_daemon')
                    report['checks']['exactOwner'] = 'passed'
                    hwnd = until(lambda: desktop.window(gui.pid, 'FLUTTER_RUNNER_WIN32_WINDOW'), 'main_window_missing')
                    until(lambda: desktop.visible(hwnd), 'main_window_never_visible')
                    if scenario == 'normal':
                        require(desktop.post(hwnd, 0x10, 0, 0), 'send_normal_close')
                        require(gui.wait(timeout=20) == 0, 'normal_gui_exit')
                    elif scenario == 'tray':
                        require(desktop.post(hwnd, 0x10, 0, 0), 'send_close_to_tray')
                        until(lambda: gui.poll() is not None or
                              (desktop.is_window(hwnd) and not desktop.visible(hwnd)),
                              'window_did_not_close_or_hide')
                        if gui.poll() is None:
                            second = launch()
                            try:
                                require(second.wait(timeout=15) == 0, 'secondary_launch_exit')
                            finally:
                                if second.poll() is None:
                                    second.terminate()
                                    second.wait(timeout=10)
                            until(lambda: desktop.visible(hwnd), 'second_launch_did_not_restore')
                            require(json.loads(runtime.read_bytes())['pid'] == record['pid'],
                                    'tray_restore_changed_daemon')
                            report['checks']['trayHideRestore'] = 'passed'
                        else:
                            require(gui.returncode == 0, 'tray_gui_exited_abnormally')
                            report['checks']['trayHideRestore'] = 'pending_tray_unavailable'
                    if scenario == 'forced':
                        require(gui.poll() is None, 'gui_exited_before_forced_termination')
                    if gui.poll() is None:
                        gui.terminate()
                        gui.wait(timeout=10)
                    processes.wait_for_exit(owner)
                    require(not runtime.exists(), 'desktop_runtime_record_remains')
                    exited = True
                    reject_owner(bootstrap, start)
                    report['checks']['exitedOwnerRejected'] = 'passed'
                    if scenario == 'normal':
                        report['checks']['normalGuiExit'] = 'passed'
                    elif scenario == 'forced':
                        report['checks']['terminatedOwner'] = 'passed'
        finally:
            if gui.poll() is None:
                gui.terminate()
                gui.wait(timeout=10)
            if not exited:
                until(lambda: not runtime.exists(), 'failed_fixture_runtime_remains', seconds=20)

    report['checks']['winCred'] = 'pending_noninteractive_or_elevated'
    if desktop.input_desktop and not administrator:
        synthetic_credentials()
        report['checks']['winCred'] = 'passed'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--arch', choices=('amd64', 'arm64'), required=True)
    parser.add_argument('--bundle', type=Path, required=True)
    parser.add_argument('--evidence', type=Path, required=True)
    args = parser.parse_args()
    report = {'status': 'failed', 'checks': {
        'nativeMenuSelection': 'pending_real_tray_input',
        'explorerRebuildAndLoss': 'pending_real_shell_lifecycle',
        'actualDpiHitTesting': 'pending_native_dpi_session',
    }}
    try:
        exercise(args.bundle.resolve(), {'amd64': 0x8664, 'arm64': 0xAA64}[args.arch], report)
        report['status'] = 'passed'
    finally:
        (args.evidence / 'portable.json').write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')


if __name__ == '__main__':
    main()
