param(
    [Parameter(Mandatory)][string]$Architecture,
    [Parameter(Mandatory)][string]$Fixtures,
    [Parameter(Mandatory)][string]$Evidence
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$expected = @{amd64='AMD64'; arm64='ARM64'}[$Architecture]
$work = Join-Path $env:PUBLIC SidraviaMSI
if (Test-Path -LiteralPath $work) { throw 'Runner already has an MSI fixture workspace' }
$null = New-Item -ItemType Directory -Path $work
$evidencePath = (New-Item -ItemType Directory -Path $Evidence).FullName
Copy-Item -LiteralPath (Resolve-Path -LiteralPath $Fixtures).Path -Destination (Join-Path $work 'fixtures') -Recurse
Copy-Item -LiteralPath "$PSScriptRoot/accept.py","$PSScriptRoot/native.py","$PSScriptRoot/install-choice.ps1" -Destination $work
$repo = (Resolve-Path "$PSScriptRoot/../../..").Path
Copy-Item -LiteralPath "$repo/tools/developer/acceptance/windows_msi_prototype.py" -Destination $work
$python = (Get-Command python.exe).Source.Replace("'", "''")
$failed = $false

foreach ($composition in 'gui','core') {
    foreach ($scenario in 'direct','recovery','official','reinstall') {
        if ($scenario -eq 'official' -and $composition -ne 'gui') { continue }
        if ($scenario -eq 'reinstall' -and $composition -ne 'core') { continue }
        $id = [Guid]::NewGuid().ToString('N')
        $name = 'smsi-' + $id.Substring(0,12)
        $password = ConvertTo-SecureString ($id + 'sM8!') -AsPlainText -Force
        $account = New-LocalUser -Name $name -Password $password -Description 'Disposable MSI acceptance user'
        $rule = 'Sidravia-MSI-fixture-' + $id
        $case = "$composition-$scenario"
        $caseDir = (New-Item -ItemType Directory -Path (Join-Path $work $case)).FullName
        $caseEvidence = (New-Item -ItemType Directory -Path (Join-Path $evidencePath $case)).FullName
        $process = $null
        try {
            Add-LocalGroupMember -SID 'S-1-5-32-545' -Member $account
            $sid = $account.SID.Value
            icacls.exe $work /grant "*$($sid):(OI)(CI)M" | Out-Null
            $firewall = @{
                Name=$rule; DisplayName=$rule; Direction='Outbound'; Action='Block'; Profile='Any'
                LocalUser="D:(A;;CC;;;$sid)"
                RemoteAddress=@('0.0.0.0-126.255.255.255','128.0.0.0-255.255.255.255',
                                '::2-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff')
            }
            New-NetFirewallRule @firewall | Out-Null
            $active = Get-NetFirewallRule -PolicyStore ActiveStore -Name $rule
            if ($active.Enabled -ne 'True' -or $active.Action -ne 'Block') { throw 'Scoped outbound policy is inactive' }
            $filter = $active | Get-NetFirewallSecurityFilter
            if ($filter.LocalUser -notlike "*$sid*") { throw 'Outbound policy does not belong to the temporary user' }

            $script = Join-Path $caseDir 'run.ps1'
            $content = @'
$ErrorActionPreference = 'Stop'
Start-Transcript -LiteralPath (Join-Path $PSScriptRoot 'runner.log')
try {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = [Security.Principal.WindowsPrincipal]::new($identity)
    $admin = $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    $session = (Get-Process -Id $PID).SessionId
    Add-Type -AssemblyName System.Windows.Forms
    $form = [Windows.Forms.Form]::new()
    try { $null = $form.Handle } finally { $form.Dispose() }
    if ($admin -or $session -eq 0 -or $env:PROCESSOR_ARCHITECTURE -cne 'EXPECTED_ARCH') {
        throw 'The candidate is not running in a native standard-user desktop'
    }
    $profileKey = "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\$($identity.User.Value)"
    $homePath = [Environment]::ExpandEnvironmentVariables((Get-ItemProperty -LiteralPath $profileKey).ProfileImagePath)
    $env:USERPROFILE = $homePath
    $env:APPDATA = Join-Path $homePath 'AppData\Roaming'
    $env:LOCALAPPDATA = Join-Path $homePath 'AppData\Local'
    $env:TEMP = Join-Path $env:LOCALAPPDATA 'Temp'
    $env:TMP = $env:TEMP
    foreach ($path in $env:APPDATA,$env:TEMP) {
        $null = New-Item -ItemType Directory -Path $path -Force
    }
    $env:PYTHONUTF8 = '1'
    $env:SIDRAVIA_MSI_ISOLATED = '1'
    [pscustomobject]@{
        administrator = $admin
        session = $session
        architecture = $env:PROCESSOR_ARCHITECTURE
        desktop = $true
        outboundPolicy = 'MSI_FIREWALL_RULE'
        case = 'MSI_TEST_CASE'
    } | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $PSScriptRoot 'runner-context.json') -Encoding UTF8
    $workspace = Split-Path -Parent $PSScriptRoot
    if ('MSI_TEST_CASE' -eq 'gui-recovery') {
        & (Join-Path $workspace 'fixtures/msi-lock.test.exe') -test.run '^TestMSIReceiptWaitDoesNotBlockApplicationStartup$' -test.v
        if ($LASTEXITCODE -ne 0) { throw 'Native MSI receipt mutex regression test failed' }
        & (Join-Path $workspace 'fixtures/msi-handoff.test.exe') '-test.run=^TestMSIWorkerDecision$' '-test.v'
        if ($LASTEXITCODE -ne 0) { throw 'Native MSI handoff decision test failed' }
    }
    $arguments = @((Join-Path $workspace 'accept.py'), (Join-Path $workspace 'fixtures'), $PSScriptRoot, 'MSI_COMPOSITION')
    $arguments += 'MSI_SCENARIO'
    & 'NATIVE_PYTHON' @arguments
    $result = $LASTEXITCODE
} finally { Stop-Transcript }
exit $result
'@
            $content = $content.Replace('NATIVE_PYTHON',$python).Replace('EXPECTED_ARCH',$expected)
            $content = $content.Replace('MSI_COMPOSITION',$composition).Replace('MSI_SCENARIO',$scenario)
            $content.Replace('MSI_TEST_CASE',$case).Replace('MSI_FIREWALL_RULE',$rule) |
                Set-Content -LiteralPath $script -Encoding utf8BOM
            $credential = [PSCredential]::new("$env:COMPUTERNAME\$name",$password)
            $powershell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
            $process = Start-Process -FilePath $powershell -ArgumentList @(
                '-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',('"' + $script + '"')
            ) -WorkingDirectory $work -Credential $credential -LoadUserProfile -PassThru
            if (!$process.WaitForExit(270000)) {
                $process.Kill($true)
                $process.WaitForExit()
                throw "MSI case $case timed out"
            }
            @{case=$case; exitCode=$process.ExitCode} | ConvertTo-Json |
                Set-Content -LiteralPath (Join-Path $caseEvidence 'result.json') -Encoding UTF8
            if ($process.ExitCode -ne 0) { throw "MSI case $case returned $($process.ExitCode)" }
        } catch {
            $failed = $true
            $_ | Out-String | Set-Content -LiteralPath (Join-Path $caseEvidence 'failure.txt') -Encoding UTF8
            Write-Warning "MSI case $case failed"
        } finally {
            if ($process) { $process.Dispose() }
            if (Get-NetFirewallRule -Name $rule -ErrorAction SilentlyContinue) {
                Remove-NetFirewallRule -Name $rule
            }
            Remove-LocalUser -Name $name
            foreach ($file in 'runner.log','runner-context.json') {
                $source = Join-Path $caseDir $file
                if (Test-Path -LiteralPath $source) { Copy-Item -LiteralPath $source -Destination $caseEvidence }
            }
            $data = Join-Path $caseDir $composition
            if (Test-Path -LiteralPath $data) {
                Get-ChildItem -LiteralPath $data -File | Where-Object {
                    $_.Extension -in '.log','.json','.stderr','.stdout'
                } | Copy-Item -Destination $caseEvidence
            }
        }
    }
}
if ($failed) { throw 'At least one standard-user MSI case failed. See its evidence.' }
