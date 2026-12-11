#!/usr/bin/env python3
"""Exercise verified Windows ARM64 portable distributions in a disposable Windows account."""

import argparse
import contextlib
import ctypes
from ctypes import wintypes
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import unicodedata
import uuid
import zipfile

from verify_distribution import require


ARM64 = 0xAA64


class WindowsProcesses:
    def __init__(self):
        kernel = ctypes.WinDLL('kernel32', use_last_error=True)
        self.open = kernel.OpenProcess
        self.open.argtypes = (wintypes.DWORD, wintypes.BOOL, wintypes.DWORD)
        self.open.restype = wintypes.HANDLE
        self.close = kernel.CloseHandle
        self.close.argtypes = (wintypes.HANDLE,)
        self.close.restype = wintypes.BOOL
        self.machine = kernel.IsWow64Process2
        self.machine.argtypes = (wintypes.HANDLE, ctypes.POINTER(wintypes.USHORT), ctypes.POINTER(wintypes.USHORT))
        self.machine.restype = wintypes.BOOL
        self.image = kernel.QueryFullProcessImageNameW
        self.image.argtypes = (wintypes.HANDLE, wintypes.DWORD, wintypes.LPWSTR, ctypes.POINTER(wintypes.DWORD))
        self.image.restype = wintypes.BOOL

        self.wait = kernel.WaitForSingleObject
        self.wait.argtypes = (wintypes.HANDLE, wintypes.DWORD)
        self.wait.restype = wintypes.DWORD

    @contextlib.contextmanager
    def process_handle(self, pid, *, synchronized=False):
        access = 0x1000 | (0x100000 if synchronized else 0)  # query information and optional SYNCHRONIZE
        handle = self.open(access, False, pid)
        if not handle:
            raise ctypes.WinError(ctypes.get_last_error())
        try:
            yield handle
        finally:
            self.close(handle)

    def inspect(self, pid, executable=None):
        with self.process_handle(pid) as handle:
            return self.inspect_handle(handle, pid, executable)

    def inspect_handle(self, handle, pid, executable=None):
        process, host = wintypes.USHORT(), wintypes.USHORT()
        if not self.machine(handle, ctypes.byref(process), ctypes.byref(host)):
            raise ctypes.WinError(ctypes.get_last_error())
        require(host.value == ARM64, 'smoke_requires_windows_arm64_host')
        if executable is not None:
            name = ctypes.create_unicode_buffer(32768)
            size = wintypes.DWORD(len(name))
            if not self.image(handle, 0, name, ctypes.byref(size)):
                raise ctypes.WinError(ctypes.get_last_error())
            require(os.path.samefile(name.value, executable), 'process_executable_mismatch')
            # IsWow64Process2 returns UNKNOWN (0) for native processes.
            require(process.value == 0, 'process_uses_emulation')
        return {'pid': pid, 'processMachine': process.value, 'nativeMachine': host.value}

    def wait_for_exit(self, handle):
        status = self.wait(handle, 20000)
        if status == 0xFFFFFFFF:
            raise ctypes.WinError(ctypes.get_last_error())
        require(status == 0, 'desktop_daemon_did_not_exit_after_its_owner')


def invoke(executable, argv, log, *, timeout=30, env=None, check=True):
    with log.open('wb') as output:
        result = subprocess.run([str(executable), *argv], cwd=executable.parent, env=env,
                                stdin=subprocess.DEVNULL, stdout=output, stderr=subprocess.STDOUT,
                                timeout=timeout, check=False)
    if check and result.returncode:
        raise RuntimeError(f'{executable.name} exited {result.returncode}, see {log.name}')
    return result.returncode


def read_runtime_bytes(path):
    kernel = ctypes.WinDLL('kernel32', use_last_error=True)
    create = kernel.CreateFileW
    create.argtypes = (wintypes.LPCWSTR, wintypes.DWORD, wintypes.DWORD,
                       wintypes.LPVOID, wintypes.DWORD, wintypes.DWORD, wintypes.HANDLE)
    create.restype = wintypes.HANDLE
    read = kernel.ReadFile
    read.argtypes = (wintypes.HANDLE, wintypes.LPVOID, wintypes.DWORD,
                     ctypes.POINTER(wintypes.DWORD), wintypes.LPVOID)
    read.restype = wintypes.BOOL
    close = kernel.CloseHandle
    close.argtypes = (wintypes.HANDLE,)
    close.restype = wintypes.BOOL
    generic_read = 0x80000000
    share_read_write_delete = 0x7
    open_existing = 3
    limit = 4096  # Same runtime document size bound as the daemon.
    buffer = ctypes.create_string_buffer(limit + 1)
    count = wintypes.DWORD()
    handle = create(str(path), generic_read, share_read_write_delete, None, open_existing, 0, None)
    if handle == ctypes.c_void_p(-1).value:
        raise ctypes.WinError(ctypes.get_last_error())
    try:
        if not read(handle, buffer, len(buffer), ctypes.byref(count), None):
            raise ctypes.WinError(ctypes.get_last_error())
    finally:
        closed = close(handle)
    if not closed:
        raise ctypes.WinError(ctypes.get_last_error())
    require(count.value <= limit, 'daemon_runtime_record_too_large')
    return buffer.raw[:count.value]


def wait_runtime(path, gui, *, retries=None):
    for _ in range(120):
        if gui is not None and gui.poll() is not None:
            raise RuntimeError(f'GUI exited before startup, code {gui.returncode}')
        try:
            return json.loads(read_runtime_bytes(path))
        except OSError as exc:
            winerror = getattr(exc, 'winerror', None)
            if winerror in (32, 33):  # ERROR_SHARING_VIOLATION, ERROR_LOCK_VIOLATION
                if retries is not None:
                    key = str(winerror)
                    retries[key] = retries.get(key, 0) + 1
            elif not isinstance(exc, FileNotFoundError):
                raise
            last_error = exc
        time.sleep(.25)
    raise RuntimeError('daemon runtime record did not appear') from last_error


def failure_result(error):
    result = {'status': 'failed', 'error': str(error)}
    winerror = getattr(error, 'winerror', None) or getattr(error.__cause__, 'winerror', None)
    if winerror is not None:
        result['winerror'] = winerror
    return result


def path_absent(path):
    try:
        path.stat()
    except FileNotFoundError:
        return True
    return False


def smoke_runtime(processes, directory, evidence, report, version, build, *, gui):
    label = report['label']
    env = dict(os.environ, SIDRAVIA_NAMESPACE='native-arm64-' + uuid.uuid4().hex)
    namespace = directory / 'namespaces' / env['SIDRAVIA_NAMESPACE']
    namespace.mkdir(parents=True)
    # Namespaces select their own profile directory. Preserve the real bundle.
    source_profiles = directory / 'institution-profiles'
    target_profiles = namespace / 'institution-profiles'
    target_profiles.mkdir()
    for profile in source_profiles.glob('*.json'):
        (target_profiles / profile.name).write_bytes(profile.read_bytes())
    ctl = directory / 'sidraviactl.exe'
    runtime = namespace / 'runtime.json'
    child = None
    desktop_daemon = None
    cleanup = report['cleanup'] = {'status': 'unconfirmed'}
    with contextlib.ExitStack() as handles:
        try:
            if gui:
                exe = directory / 'Sidravia.exe'
                with (evidence / f'{label}-gui.log').open('wb') as output:
                    child = subprocess.Popen([str(exe), '--skip-auto-login', '--start-visible'],
                                             cwd=directory, env=env, stdin=subprocess.DEVNULL,
                                             stdout=output, stderr=subprocess.STDOUT)
                report['gui'] = processes.inspect(child.pid, exe)
            else:
                invoke(ctl, ['daemon', 'start'], evidence / f'{label}-start.log', env=env)
            retries = report['runtimeSharingRetries'] = {}
            record = wait_runtime(runtime, child, retries=retries)
            require(record.get('buildId') == build and record.get('productVersion') == version, 'daemon_runtime_identity_mismatch')
            daemon = directory / 'sidraviad.exe'
            if gui:
                handle = handles.enter_context(processes.process_handle(record['pid'], synchronized=True))
                report['daemon'] = processes.inspect_handle(handle, record['pid'], daemon)
                desktop_daemon = handle
            else:
                report['daemon'] = processes.inspect(record['pid'], daemon)
            status = evidence / f'{label}-ipc.log'
            mode = 'desktop' if gui else 'headless'
            for _ in range(20):
                code = invoke(ctl, ['daemon', 'status'], status, timeout=8, env=env, check=False)
                output = status.read_text(encoding='utf-8', errors='replace')
                running = '(running)' in unicodedata.normalize('NFKC', output)
                if not code and running and all(token in output for token in (version, build, mode)):
                    break
                if child is not None and child.poll() is not None:
                    raise RuntimeError('GUI exited before live Build ID and mode were confirmed')
                time.sleep(.25)
            else:
                raise RuntimeError(f'IPC did not report the expected build and mode, see {status.name}')
            report['ipc'] = {'buildId': build, 'version': version, 'mode': mode}
        except BaseException as startup_error:
            report['startup'] = failure_result(startup_error)
            raise
        else:
            report['startup'] = {'status': 'passed'}
        finally:
            try:
                if child is not None:
                    # The desktop daemon observes its own GUI owner's exit.
                    if child.poll() is None:
                        child.terminate()
                        child.wait(timeout=15)
                    cleanup['guiExited'] = True
                if desktop_daemon is not None:
                    processes.wait_for_exit(desktop_daemon)
                    report['shutdown'] = 'desktop_owner_exit'
                    cleanup['daemonExited'] = True
                elif not gui:
                    invoke(ctl, ['daemon', 'stop'], evidence / f'{label}-stop.log', env=env)
                    cleanup['stopCommandPassed'] = True
                cleanup['runtimeRecordAbsent'] = path_absent(runtime)
                if child is not None and desktop_daemon is None:
                    # No validated process handle is available after an early startup error.
                    # Observe only our runtime path briefly, without claiming daemon exit.
                    for _ in range(8):
                        if cleanup['runtimeRecordAbsent']:
                            break
                        time.sleep(.25)
                        cleanup['runtimeRecordAbsent'] = path_absent(runtime)
                require(cleanup['runtimeRecordAbsent'], 'daemon_runtime_record_remains')
                if not gui or desktop_daemon is not None or child is None:
                    cleanup['status'] = 'passed'
            except Exception as cleanup_error:
                cleanup.update(failure_result(cleanup_error))
                if report['startup']['status'] == 'passed':
                    raise


def check_build(directory, version, build):
    info = (directory / 'BUILD-INFO.txt').read_text(encoding='utf-8').splitlines()
    require({f'ProductVersion: {version}', f'BuildID: {build}', 'Target: windows-arm64'} <= set(info),
            'windows_arm64_candidate_identity_mismatch')


@contextlib.contextmanager
def fixture_directory(summary):
    root = Path(tempfile.mkdtemp(prefix='sdra64-'))
    try:
        yield root
    except BaseException:
        summary['fixtureDirectory'] = str(root)
        summary['fixtureCleanup'] = {'status': 'retained'}
        raise
    try:
        shutil.rmtree(root)
        require(path_absent(root), 'fixture_directory_remains')
    except Exception as cleanup_error:
        summary['fixtureDirectory'] = str(root)
        summary['fixtureCleanup'] = failure_result(cleanup_error)
        raise
    summary['fixtureCleanup'] = {'status': 'passed'}


def exercise(args, summary):
    e = args.evidence
    processes = WindowsProcesses()
    summary['host'] = processes.inspect(os.getpid())
    base = f'sidravia-v{args.version}-windows-arm64'
    with fixture_directory(summary) as root:
        for kind, source in (('core', args.core_distribution), ('gui', args.distribution)):
            directory = root / f'portable-{kind}'
            with zipfile.ZipFile(source / f'{base}-{kind}-portable.zip') as archive:
                archive.extractall(directory)
            require((directory / 'sidravia.layout').read_bytes() in (b'sidravia-layout-v1 portable core\n', b'sidravia-layout-v1 portable gui\n'), 'portable_layout_invalid')
            require(not (directory / 'sidraviaupdater.exe').exists(), 'portable_updater_unexpected')
            check_build(directory, args.version, args.build_id)
            report = {'label': f'portable-{kind}', 'layout': 'portable'}
            summary['checks'].append(report)
            smoke_runtime(processes, directory, e, report, args.version, args.build_id, gui=kind == 'gui')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--distribution', type=Path, required=True)
    parser.add_argument('--core-distribution', type=Path, required=True)
    parser.add_argument('--evidence', type=Path, required=True)
    parser.add_argument('--version', required=True)
    parser.add_argument('--build-id', required=True)
    args = parser.parse_args()
    require(os.name == 'nt', 'smoke_requires_windows')
    for field in ('distribution', 'core_distribution', 'evidence'):
        setattr(args, field, getattr(args, field).resolve())
    args.evidence.mkdir()
    summary = {'buildId': args.build_id, 'version': args.version, 'checks': [], 'status': 'failed'}
    try:
        exercise(args, summary)
        summary['status'] = 'passed'
    except Exception as exc:
        summary['error'] = str(exc)
        raise
    finally:
        (args.evidence / 'receipt.json').write_text(json.dumps(summary, indent=2) + '\n', encoding='utf-8')


if __name__ == '__main__':
    main()
