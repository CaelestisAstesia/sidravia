"""Disposable hosted Windows trial. No service startup or operator provisioning."""
import ctypes
import json
import os
from pathlib import Path
import re
import subprocess
import sys

from trial import CODES, VERSIONS, REPO, digest, rollback

ENV = os.environ
OUTPUT = REPO / 'upgrade-receipt'
INPUTS = {key: REPO / 'fixtures' / f'upgrade-{key}.msi' for key in ('a', 'b', 'fault')}
INPUTS['files'] = REPO / 'fixtures/upgrade-files.json'


def guard():
    if (sys.platform != 'win32' or ctypes.sizeof(ctypes.c_void_p) != 8
            or ENV.get('RUNNER_ENVIRONMENT') != 'github-hosted' or ENV.get('GITHUB_ACTIONS') != 'true'
            or ENV.get('RUNNER_ARCH') != 'X64' or Path.cwd() != REPO
            or Path(ENV['GITHUB_WORKSPACE']).resolve() != REPO or not ctypes.windll.shell32.IsUserAnAdmin()):
        raise RuntimeError('requires disposable hosted Windows x64 administrator')
    head = subprocess.check_output(['git', 'rev-parse', 'HEAD'], text=True).strip()
    if head != ENV['GITHUB_SHA'] or not re.fullmatch('[0-9a-f]{40}', head):
        raise RuntimeError('checkout mismatch')
    hashes = {}
    for key, path in INPUTS.items():
        if path.is_symlink() or digest(path) != ENV['EXPECTED_UPGRADE_' + key.upper()]:
            raise RuntimeError('unexpected fixture: ' + key)
        hashes[key] = ENV['EXPECTED_UPGRADE_' + key.upper()]
    if len(set(hashes.values())) != len(INPUTS):
        raise RuntimeError('duplicate trial inputs')
    return hashes


def product(key, field='State'):
    value = ctypes.create_unicode_buffer(1024)
    length = ctypes.c_uint(len(value))
    result = ctypes.windll.msi.MsiGetProductInfoExW(CODES[key], None, 4, field, value, ctypes.byref(length))
    if result == 1605 and field == 'State':
        return None
    if result or (field == 'State' and value.value != '5'):
        raise RuntimeError(f'unexpected {key} machine registration: {field} / {result}')
    return value.value


def snapshot(root, key, manifests):
    if {k for k in CODES if product(k)} != ({key} if key else set()) or root.exists() != bool(key):
        raise RuntimeError('unexpected product or directory')
    if key:
        if product(key, 'VersionString') != VERSIONS[key] or Path(product(key, 'InstallLocation')) != root:
            raise RuntimeError('unexpected version or location')
        subprocess.run([sys.executable, 'tools/developer/windows_service_layout.py'],
                       env=dict(ENV, SIDRAVIA_TEST_MACHINE_MSI_DIR=str(root)), check=True, timeout=200)
    script = r"""
$ErrorActionPreference = 'Stop'
if (Test-Path 'HKLM:\SOFTWARE\Sidravia\Service') { throw 'Unexpected operator registration' }
$products = 'HKLM:\SOFTWARE\Sidravia\Installer\Products'
$names = @(if (Test-Path $products) { (Get-Item $products).GetValueNames() })
$svc = Get-CimInstance Win32_Service -Filter "Name='Sidravia'"
$key = Test-Path 'HKLM:\SYSTEM\CurrentControlSet\Services\Sidravia'
if (!$env:TRIAL_CODE) {
    if ($svc -or $key -or $names.Count) { throw 'Residual installation' }
    return
}
if ($names.Count -ne 1 -or $names[0] -ne $env:TRIAL_CODE -or
    (Get-Item $products).GetValue($env:TRIAL_CODE) -ne 'manual') { throw 'Generation mismatch' }
$root = Join-Path $env:ProgramFiles Sidravia
$exe = Join-Path $root sidraviad.exe
if (!$key -or !$svc -or $svc.State -ne 'Stopped' -or $svc.ProcessId -ne 0 -or
    $svc.StartMode -ne 'Manual' -or $svc.StartName -ne 'NT SERVICE\Sidravia' -or
    $svc.PathName -ne ('"' + $exe + '" --windows-service Sidravia')) { throw 'SCM mismatch' }
$sddl = sc.exe sdshow Sidravia
if ($LASTEXITCODE -or !$sddl) { throw 'Missing service ACL' }
$acl = @{}
foreach ($item in @((Get-Item $root)) + @(Get-ChildItem $root -Force -Recurse)) {
    if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Unexpected link' }
    $acl[$item.FullName] = (Get-Acl -LiteralPath $item.FullName).Sddl
}
@{service=$sddl; acl=$acl; type=$svc.ServiceType} | ConvertTo-Json -Compress
"""
    output = subprocess.check_output(['pwsh', '-NoProfile', '-NonInteractive', '-Command', script],
                                     env=dict(ENV, TRIAL_CODE=CODES.get(key, '')), text=True, timeout=60)
    if key:
        files = {p.relative_to(root).as_posix(): digest(p) for p in root.rglob('*') if p.is_file()}
        if files != manifests[key]['files']:
            raise RuntimeError(f'installed files differ from {key}')
        return dict(files=files, permissions=json.loads(output), product=CODES[key], version=VERSIONS[key])


def run(case, key, remove=False):
    guard()
    log = OUTPUT / (case + '.log')
    args = [Path(ENV['SystemRoot']) / 'System32/msiexec.exe', '/x' if remove else '/i',
            INPUTS[key], '/qn', '/norestart', '/l*v', log]
    if key == 'fault':
        args.append('SIDRAVIA_TEST_FAIL=1')
    code = subprocess.run(args, timeout=120).returncode
    raw = log.read_bytes()
    text = raw.decode('utf-16' if raw.startswith(b'\xff\xfe') else 'mbcs', errors='replace')
    if code != (1603 if key == 'fault' or case == 'downgrade' else 0):
        for line in text.splitlines():
            if line.startswith('Action ended ') and ('Return value 3' in line or 'RemoveExistingProducts.' in line):
                print(line[:160])
        raise RuntimeError(f'{case} returned {code}')
    if key == 'fault':
        rollback.verify_fault(text, '/i')
    if key == 'fault' or case == 'retry':
        if not re.search(r'Action ended [^\r\n]+: RemoveExistingProducts\. Return value 1\.', text):
            raise RuntimeError('missing successful removal of A')
    if case == 'downgrade':
        blocked = re.search(r'Action ended [^\r\n]+: LaunchConditions\. Return value 3\.', text)
        reason = 'Uninstall the previous machine test before installing.'
        if not blocked or reason not in text[:blocked.start()] or not any('SIDRAVIA_MACHINE_PRODUCTS' in line and CODES['b'] in line
                                  for line in text.splitlines()):
            raise RuntimeError('missing detection of B or downgrade rejection')
    return dict(case=case, exit=code, log_sha256=digest(log))


def main():
    hashes = guard()
    manifests = json.loads(INPUTS['files'].read_text(encoding='utf-8'))
    if any(manifests[k]['sha256'] != hashes[k] for k in CODES):
        raise RuntimeError('manifest mismatch')
    OUTPUT.mkdir()
    (REPO / 'service-receipt').mkdir()
    root = Path(ENV['ProgramFiles']) / 'Sidravia'
    steps = []
    report = dict(schema=1, sha=ENV['GITHUB_SHA'], hashes=hashes, steps=steps, passed=False, clean=False)
    try:
        snapshot(root, None, manifests)
        try:
            steps.append(run('install-a', 'a'))
            report['a'] = snapshot(root, 'a', manifests)
            steps.append(run('upgrade-fault', 'fault'))
            if snapshot(root, 'a', manifests) != report['a']:
                raise RuntimeError('rollback changed A')
            report['restored'] = True
            steps.append(run('retry', 'b'))
            report['b'] = snapshot(root, 'b', manifests)
            steps.append(run('downgrade', 'a'))
            if snapshot(root, 'b', manifests) != report['b']:
                raise RuntimeError('downgrade changed B')
            report['downgrade_rejected'] = True
        finally:
            for key in ('b', 'a'):
                if product(key):
                    steps.append(run('remove-' + key, key, remove=True))
            snapshot(root, None, manifests)
            report['clean'] = True
        report['passed'] = True
    finally:
        (OUTPUT / 'result.json').write_text(json.dumps(report, indent=2), encoding='utf-8')
        print(json.dumps({k: v for k, v in report.items() if k not in CODES}))


if __name__ == '__main__':
    main()
