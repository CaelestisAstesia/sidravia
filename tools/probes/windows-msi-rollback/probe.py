"""Run only on a fresh disposable GitHub-hosted Windows x64 runner."""
import ctypes
import json
import os
from pathlib import Path
import re
import subprocess
import sys

from prepare import digest, FAULT, PRODUCT

REPO = Path(__file__).resolve().parents[3]
OUTPUT = REPO / 'rollback-receipt'
PACKAGE = REPO / 'fixtures/rollback.msi'
ENV = os.environ


def guard():
    if (sys.platform != 'win32' or ctypes.sizeof(ctypes.c_void_p) != 8
            or ENV.get('RUNNER_ENVIRONMENT') != 'github-hosted' or ENV.get('GITHUB_ACTIONS') != 'true'
            or ENV.get('RUNNER_ARCH') != 'X64' or Path.cwd() != REPO
            or Path(ENV['GITHUB_WORKSPACE']).resolve() != REPO or not ctypes.windll.shell32.IsUserAnAdmin()):
        raise RuntimeError('requires disposable hosted Windows x64 administrator')
    head = subprocess.check_output(['git', 'rev-parse', 'HEAD'], text=True).strip()
    if head != ENV['GITHUB_SHA'] or not re.fullmatch('[0-9a-f]{40}', head):
        raise RuntimeError('checkout mismatch')
    for name in ('machine', 'rollback'):
        path = PACKAGE.with_name(name + '.msi')
        if path.is_symlink() or digest(path) != ENV['EXPECTED_' + name.upper()]:
            raise RuntimeError('unexpected fixture: ' + name)
    if ENV['EXPECTED_MACHINE'] == ENV['EXPECTED_ROLLBACK']:
        raise RuntimeError('missing fault injection')


def installed():
    state = ctypes.create_unicode_buffer(32)
    length = ctypes.c_uint(len(state))
    result = ctypes.windll.msi.MsiGetProductInfoExW(PRODUCT, None, 4, 'State', state, ctypes.byref(length))
    if result == 1605:  # ERROR_UNKNOWN_PRODUCT
        return False
    if result or state.value != '5':
        raise RuntimeError(f'unexpected machine registration: {result} / {state.value}')
    return True


def snapshot(root, present):
    if installed() != present or root.exists() != present:
        raise RuntimeError('unexpected product registration or directory')
    if present:
        subprocess.run([sys.executable, 'tools/developer/windows_service_layout.py'],
                       env=dict(ENV, SIDRAVIA_TEST_MACHINE_MSI_DIR=str(root)), check=True, timeout=200)
    # Read the SCM projection, registry, SCM ACL and installed directory ACL.
    script = r"""
$ErrorActionPreference = 'Stop'
$svc = Get-CimInstance Win32_Service -Filter "Name='Sidravia'"
$key = Test-Path -LiteralPath 'HKLM:\SYSTEM\CurrentControlSet\Services\Sidravia'
$marker = [Microsoft.Win32.Registry]::GetValue('HKEY_LOCAL_MACHINE\Software\Sidravia\Installer\Products', $env:PROBE_CODE, $null)
if ($env:PROBE_PRESENT -eq 'False') {
    if ($svc -or $key -or $null -ne $marker) { throw 'Residual service or generation' }
    return
}
$root = Join-Path $env:ProgramFiles Sidravia
$exe = Join-Path $root sidraviad.exe
if (!$key -or $marker -ne 'manual' -or !$svc -or $svc.State -ne 'Stopped' -or
    $svc.StartMode -ne 'Manual' -or $svc.StartName -ne 'NT SERVICE\Sidravia' -or
    $svc.PathName -ne ('"' + $exe + '" --windows-service Sidravia')) { throw 'Service or generation mismatch' }
$sddl = sc.exe sdshow Sidravia
if ($LASTEXITCODE -or !$sddl) { throw 'Cannot verify service ACL' }
@{service=$sddl; directory=(Get-Acl -LiteralPath $root).Sddl; type=$svc.ServiceType} | ConvertTo-Json -Compress
"""
    result = subprocess.check_output(['pwsh', '-NoProfile', '-NonInteractive', '-Command', script],
                                     env=dict(ENV, PROBE_CODE=PRODUCT, PROBE_PRESENT=str(present)),
                                     text=True, timeout=60)
    if not present:
        return
    files = {path.relative_to(root).as_posix(): digest(path) for path in root.rglob('*') if path.is_file()}
    if not {'sidraviad.exe', 'sidraviamanager.exe', 'sidraviactl.exe', 'sidraviaupdater.exe',
            'sidravia.layout', 'institution-profiles/jlu.json', 'Sidravia.exe'} <= files.keys():
        raise RuntimeError('fixture payload incomplete')
    return files, json.loads(result)


def verify_fault(text, action):
    # The fault must terminate this installation after a completed script.
    match = re.search(r'Action ended [^\r\n]+: InstallExecute\. Return value 1\.', text)
    if not match or not re.search(r'Action ended [^\r\n]+: ' + FAULT + r'\. Return value 3\.', text[match.end():]):
        raise RuntimeError('missing completed InstallExecute followed by the injected failure')
    operation = 'ServiceInstall' if action == '/i' else 'ServiceControl'
    if not re.search(r'Executing op: ' + operation + r'\([^\r\n]*Name=Sidravia[,)]', text[:match.start()]):
        raise RuntimeError('missing service operation before injected failure: ' + operation)
    return operation


def run_msi(case, action, fail=False):
    guard()
    log = OUTPUT / (case + '.log')
    args = [Path(ENV['SystemRoot']) / 'System32/msiexec.exe', action, PACKAGE, '/qn', '/norestart', '/l*v', log]
    if fail:
        args.append('SIDRAVIA_TEST_FAIL=1')
    code = subprocess.run(args, timeout=120).returncode
    raw = log.read_bytes()
    text = raw.decode('utf-16' if raw.startswith(b'\xff\xfe') else 'mbcs', errors='replace')
    try:
        if code != (1603 if fail else 0):
            raise RuntimeError(f'{case} returned {code}')
        if fail:
            operation = verify_fault(text, action)
    except Exception:
        for line in text.splitlines():
            if line.startswith('Action ended ') and any(x in line for x in ('InstallExecute.', FAULT, 'Return value 3')):
                print(line[:180])
        raise
    return dict(case=case, exit=code, injected=fail, executed=operation if fail else None, log_sha256=digest(log))


def main():
    guard()
    OUTPUT.mkdir()
    (REPO / 'service-receipt').mkdir()
    root = Path(ENV['ProgramFiles']) / 'Sidravia'
    steps = []
    report = dict(schema=1, sha=ENV['GITHUB_SHA'], product=PRODUCT, parent=ENV['EXPECTED_MACHINE'],
                  rollback=ENV['EXPECTED_ROLLBACK'], steps=steps, passed=False, clean=False)
    try:
        snapshot(root, False)
        try:
            steps.append(run_msi('install-fault', '/i', True))
            snapshot(root, False)
            report['install_reverted'] = True
            steps.append(run_msi('install', '/i'))
            before = snapshot(root, True)
            steps.append(run_msi('uninstall-fault', '/x', True))
            if snapshot(root, True) != before:
                raise RuntimeError('rollback changed files, directory ACL, service type or service ACL')
            report.update(uninstall_reverted=True, files=before[0])
        finally:
            # Only the original machine context and package can remove the fixture.
            # Never delete a service, directory or product registration by hand.
            if installed():
                steps.append(run_msi('uninstall', '/x'))
            snapshot(root, False)
            report['clean'] = True
        report['passed'] = True
    finally:
        (OUTPUT / 'result.json').write_text(json.dumps(report, indent=2), encoding='utf-8')
        print(json.dumps(report))


if __name__ == '__main__':
    main()
