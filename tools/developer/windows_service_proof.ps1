# Run from the candidate checkout on a disposable GitHub-hosted Windows runner.
[CmdletBinding(PositionalBinding=$false)]
param([switch]$Observe, [switch]$SetupOnly)
if ($SetupOnly -and !$Observe) { throw "Setup evidence requires observation" }

$ErrorActionPreference = 'Stop'
if (!$IsWindows -or ![Environment]::Is64BitProcess -or $env:GITHUB_ACTIONS -ne 'true' -or
    $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or $env:RUNNER_ARCH -ne 'X64') {
    throw 'Disposable hosted Windows x64 runner required'
}
$account = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
if (!$account.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Administrator required'
}
$repo = (Resolve-Path -LiteralPath "$PSScriptRoot/../..").Path
if ($PWD.Path -ne $repo -or $env:GITHUB_WORKSPACE -ne $repo -or $env:GITHUB_SHA -notmatch '^[0-9a-f]{40}$') {
    throw 'Expected candidate checkout as working directory'
}
$head = git rev-parse HEAD
if ($LASTEXITCODE -ne 0 -or $head -ne $env:GITHUB_SHA) { throw 'Incorrect candidate' }
$probe = 'tools/probes/windows-service/observe.ps1'
if ($Observe) {
    git ls-files --error-unmatch -- $probe | Out-Null
    if ($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $probe -PathType Leaf) -or
        (Get-Item -LiteralPath $probe).LinkType) { throw 'Missing or linked observation script' }
    git diff --quiet HEAD -- $probe
    if ($LASTEXITCODE -ne 0) { throw 'Observation script differs from candidate' }
}

$root = Join-Path $env:ProgramFiles Sidravia
$key = 'HKLM:\SYSTEM\CurrentControlSet\Services\Sidravia'
$msi = (Resolve-Path -LiteralPath 'fixtures/machine.msi').Path
function Assert-EmptyInstallation([string]$Message) {
    if ((Test-Path -LiteralPath $root) -or (Test-Path -LiteralPath $key) -or
        (Get-CimInstance Win32_Service -Filter "Name='Sidravia'")) { throw $Message }
}
function Invoke-FixtureMSI([ValidateSet('/i','/x')][string]$Action, [string]$Log) {
    if ($env:EXPECTED_MACHINE -notmatch '^[0-9a-f]{64}$' -or
        (Get-FileHash -Algorithm SHA256 -LiteralPath $msi).Hash -ne $env:EXPECTED_MACHINE) {
        throw 'Machine package digest mismatch'
    }
    $run = Start-Process (Join-Path $env:SystemRoot 'System32/msiexec.exe') -Wait -PassThru `
        -ArgumentList "$Action `"$msi`" /qn /norestart /l*v $Log"
    if ($run.ExitCode -ne 0) {
        if (Test-Path -LiteralPath $Log) {
            Select-String -LiteralPath $Log -Pattern 'Return value 3' -Context 6,0
        }
        throw "MSI action $Action failed: $($run.ExitCode)"
    }
}

Assert-EmptyInstallation 'Existing installation'
New-Item -ItemType Directory -Path 'service-receipt' | Out-Null
$proof = @{
    schema = 1
    sha = $head
    runner = $env:RUNNER_ENVIRONMENT
    os = $env:RUNNER_OS
    arch = $env:RUNNER_ARCH
    admin = $true
    machine_sha256 = (Get-FileHash -Algorithm SHA256 -LiteralPath $msi).Hash.ToLowerInvariant()
    registered = $false
    setupOnly = [bool]$SetupOnly
    observed = $false
    cleanup = $false
}
$installed = $false
$previous = $env:SIDRAVIA_TEST_MACHINE_MSI_DIR
try {
    if ($Observe) {
        go test -count=1 -json -run '^TestMachineServiceOwnership$' ./internal/installation/msi > service-receipt/ownership.jsonl
        if ($LASTEXITCODE -ne 0) { throw 'Machine service ownership test failed' }
    }
    Invoke-FixtureMSI /i machine-install.log
    $installed = $true
    $svc = Get-CimInstance Win32_Service -Filter "Name='Sidravia'"
    if (!$svc -or $svc.State -ne 'Stopped' -or $svc.StartMode -ne 'Manual' -or
        $svc.StartName -ne 'NT SERVICE\Sidravia') { throw 'Unexpected service registration' }
    $exe = Join-Path $root sidraviad.exe
    if ($svc.PathName -ne ('"' + $exe + '" --windows-service Sidravia')) {
        throw 'Unexpected service command'
    }
    $proof.registered = $true
    $env:SIDRAVIA_TEST_MACHINE_MSI_DIR = $root
    python tools/developer/windows_service_layout.py
    if ($LASTEXITCODE -ne 0) { throw 'Machine scope was not recognized' }
    Write-Output 'machine_service_registered=true account=virtual start=manual state=stopped'
    if ($Observe) {
        $arguments = @()
        if ($SetupOnly) { $arguments += '-SetupOnly' }
        & (Join-Path $PSHOME 'pwsh.exe') -NoProfile -NonInteractive -File (Join-Path $repo $probe) @arguments
        if ($LASTEXITCODE -ne 0) { throw 'Service observation failed' }
        $proof.observed = $true
    }
} finally {
    $env:SIDRAVIA_TEST_MACHINE_MSI_DIR = $previous
    try {
        try {
            if ($installed) { Invoke-FixtureMSI /x machine-uninstall.log }
        } finally {
            Assert-EmptyInstallation 'Residual installation'
        }
        if ($installed) {
            $proof.cleanup = $true
            Write-Output 'service_removed=true directory_removed=true'
        }
    } finally {
        $proof | ConvertTo-Json | Set-Content -LiteralPath 'service-receipt/service.json' -Encoding utf8
    }
}
if ($SetupOnly) {
    python -c "import os,sys,json; sys.path.insert(0,'tools/developer'); from windows_service_receipt import inspect_setup; from pathlib import Path; print(json.dumps(inspect_setup(Path('service-receipt'),os.environ['GITHUB_SHA'],os.environ['EXPECTED_MACHINE'])))"
    if ($LASTEXITCODE) { throw 'Incomplete setup-only receipt' }
} elseif ($Observe) {
    python tools/developer/dev.py report service-receipt --kind windows-service --expected-sha $env:GITHUB_SHA `
        --expected-machine-sha256 $env:EXPECTED_MACHINE --format json
    if ($LASTEXITCODE -ne 0) { throw 'Incomplete service receipt' }
}
