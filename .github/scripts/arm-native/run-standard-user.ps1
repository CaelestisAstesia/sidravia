param(
    [Parameter(Mandatory)][ValidateSet('gui','core')][string]$Composition,
    [Parameter(Mandatory)][string]$Fixtures,
    [Parameter(Mandatory)][string]$Evidence,
    [ValidateSet('migration','managed-preflight','managed-handoff','managed-recovery-ordinary','managed-recovery-advanced','wincred','wincred-missing')]
    [string]$Mode = 'migration'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$wincredFixture = $Mode -like 'wincred*'
$fixtureArchitecture = if ($wincredFixture) { 'AMD64' } else { 'ARM64' }
if ($env:RUNNER_ENVIRONMENT -cne 'github-hosted' -or $env:PROCESSOR_ARCHITECTURE -cne $fixtureArchitecture) {
    throw "An ephemeral, native GitHub Windows $fixtureArchitecture runner is required."
}

$id = [Guid]::NewGuid().ToString('N')
$userName = 'smsi-' + $id.Substring(0,12)
$work = (New-Item -ItemType Directory -Path (Join-Path $env:PUBLIC "Sidravia-$id")).FullName
$out = (New-Item -ItemType Directory -Path $Evidence).FullName
$rule = "Sidravia-MSI-fixture-$id"
$account = $null
$sid = $null
$process = $null
$activeRecovery = $Mode -like 'managed-recovery-*'
$mayDetach = $activeRecovery -or $Mode -eq 'managed-handoff'

function Restore-WinCredFixtureAccess {
    # The stock app grants its protected portable data to the disposable
    # user and SYSTEM only. Reclaim the exact fixture after that user exits.
    if ($sid -and ((Get-LocalUser -Name $userName -ErrorAction SilentlyContinue) -or
                  (Get-CimInstance Win32_UserProfile -Filter "SID='$sid'"))) {
        throw 'The WinCred fixture account and profile must be removed before reclaiming its files.'
    }
    $root = Get-Item -LiteralPath $work -Force
    if ($root.FullName -ine [IO.Path]::GetFullPath((Join-Path $env:PUBLIC "Sidravia-$id")) -or !$root.PSIsContainer) {
        throw 'The WinCred cleanup path does not match the owned fixture.'
    }
    $entries = [Collections.Generic.Stack[IO.FileSystemInfo]]::new()
    $entries.Push($root)
    while ($entries.Count -gt 0) {
        $entry = $entries.Pop()
        if ($entry.Attributes -band [IO.FileAttributes]::ReparsePoint) {
            throw 'The WinCred cleanup found a reparse point in the owned fixture.'
        }
        takeown.exe /F $entry.FullName /A | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Taking ownership of WinCred fixture data failed.' }
        icacls.exe $entry.FullName /grant:r '*S-1-5-32-544:F' /L /Q | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Granting access to WinCred fixture data failed.' }
        if ($entry.PSIsContainer) {
            foreach ($child in Get-ChildItem -LiteralPath $entry.FullName -Force) { $entries.Push($child) }
        }
    }
}

try {
    Copy-Item -LiteralPath (Resolve-Path $Fixtures).Path -Destination (Join-Path $work 'fixtures') -Recurse
    Copy-Item -LiteralPath "$PSScriptRoot/../../../tools/developer/windows_arm64_smoke.py",
        "$PSScriptRoot/../../../tools/developer/verify_distribution.py" -Destination $work
    if ($wincredFixture) {
        Copy-Item -LiteralPath "$PSScriptRoot/check-wincred.py" -Destination $work
        if ($Mode -eq 'wincred-missing') {
            Copy-Item -LiteralPath "$PSScriptRoot/read-recovery-ipc.ps1" -Destination $work
        }
    } else {
        Copy-Item -LiteralPath "$PSScriptRoot/check-msi.py","$PSScriptRoot/install-choice.ps1","$PSScriptRoot/recovery_peer.py" -Destination $work
    }
    if ($activeRecovery) {
        Copy-Item -LiteralPath "$PSScriptRoot/read-recovery-ipc.ps1" -Destination $work
        Copy-Item -LiteralPath "$PSScriptRoot/../../../tools/drcom520d_mock_server/src" -Destination (Join-Path $work 'mock-source') -Recurse
        Copy-Item -LiteralPath "$PSScriptRoot/../../../tools/drcom520d_mock_server/examples/accounts.json" -Destination (Join-Path $work 'recovery-accounts-template.json')
        Copy-Item -LiteralPath "$PSScriptRoot/../../../internal/connection/profile/data/jlu.json" -Destination (Join-Path $work 'recovery-profile-template.json')
    }
    $python = (Get-Command python.exe).Source
    $password = ConvertTo-SecureString ([Guid]::NewGuid().ToString('N') + 'sM8!') -AsPlainText -Force
    $account = New-LocalUser -Name $userName -Password $password -Description 'Disposable MSI acceptance user'
    Add-LocalGroupMember -SID 'S-1-5-32-545' -Member $account
    $sid = $account.SID.Value
    icacls.exe $work /grant "*$($sid):(OI)(CI)M" | Out-Null

    $null = New-NetFirewallRule -Name $rule -DisplayName $rule -Direction Outbound -Action Block -Profile Any `
        -LocalUser "D:(A;;CC;;;$sid)" `
        -RemoteAddress @('0.0.0.0-126.255.255.255','128.0.0.0-255.255.255.255', '::2-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff')
    $active = Get-NetFirewallRule -PolicyStore ActiveStore -Name $rule
    $filter = $active | Get-NetFirewallSecurityFilter
    if ($active.Enabled -ne 'True' -or $active.Action -ne 'Block' -or $filter.LocalUser -notlike "*$sid*") {
        throw 'The ordinary-user fixture has no verified outbound isolation.'
    }

    $inner = @'
param($Python, $Composition, $ExpectedSid, $Mode, $ExpectedArchitecture)
$ErrorActionPreference = 'Stop'
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$principal = [Security.Principal.WindowsPrincipal]::new($identity)
$admin = $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
$session = (Get-Process -Id $PID).SessionId
Add-Type -AssemblyName System.Windows.Forms
$form = [Windows.Forms.Form]::new()
try { $null = $form.Handle } finally { $form.Dispose() }
if ($identity.User.Value -cne $ExpectedSid -or $admin -or $session -eq 0 -or $env:PROCESSOR_ARCHITECTURE -cne $ExpectedArchitecture) {
    throw 'A native, ordinary-user desktop is required.'
}
$homePath = [Environment]::ExpandEnvironmentVariables(
    (Get-ItemProperty -LiteralPath "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\$($identity.User.Value)").ProfileImagePath)
$env:USERPROFILE = $homePath
$env:APPDATA = Join-Path $homePath 'AppData\Roaming'
$env:LOCALAPPDATA = Join-Path $homePath 'AppData\Local'
$env:TEMP = Join-Path $env:LOCALAPPDATA 'Temp'
$env:TMP = $env:TEMP
$env:PYTHONUTF8 = '1'
Remove-Item Env:SIDRAVIA_NAMESPACE -ErrorAction SilentlyContinue
$null = New-Item -ItemType Directory -Path $env:APPDATA,$env:TEMP -Force
[pscustomobject]@{administrator=$admin; sid=$identity.User.Value; session=$session; desktop=$true; architecture=$env:PROCESSOR_ARCHITECTURE} |
    ConvertTo-Json | Set-Content -LiteralPath (Join-Path $PSScriptRoot 'result/runner-context.json') -Encoding UTF8
if ($Mode -eq 'wincred-missing') {
    & $Python (Join-Path $PSScriptRoot 'check-wincred.py') missing
} elseif ($Mode -eq 'wincred') {
    & $Python (Join-Path $PSScriptRoot 'check-wincred.py')
} else {
    & $Python (Join-Path $PSScriptRoot 'check-msi.py') $Composition $Mode
}
exit $LASTEXITCODE
'@
    $innerPath = Join-Path $work 'run.ps1'
    $inner | Set-Content -LiteralPath $innerPath -Encoding utf8BOM
    $null = New-Item -ItemType Directory -Path (Join-Path $work 'result')
    $credential = [PSCredential]::new("$env:COMPUTERNAME\$userName",$password)
    $arguments = @('-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',('"' + $innerPath + '"'),('"' + $python + '"'),$Composition,$sid,$Mode,$fixtureArchitecture)
    $process = Start-Process -FilePath "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" `
        -ArgumentList $arguments -WorkingDirectory $work -Credential $credential -LoadUserProfile -PassThru `
        -RedirectStandardOutput (Join-Path $work 'result/runner.stdout') `
        -RedirectStandardError (Join-Path $work 'result/runner.stderr')
    if (!$process.WaitForExit(330000)) {
        if ($mayDetach) { $process.Kill() } else { $process.Kill($true) }
        $process.WaitForExit()
        throw 'The ordinary-user fixture timed out.'
    }
    if ($process.ExitCode -ne 0) {
        throw "The ordinary-user fixture exited $($process.ExitCode). See the native evidence."
    }
} finally {
    $workerStarted = $null -ne $process
    if ($process) { $process.Dispose() }
    $cleanupFailures = [Collections.Generic.List[string]]::new()
    try {
        $result = Join-Path $work 'result'
        if (Test-Path -LiteralPath $result) {
            Copy-Item -Path "$result/*" -Destination $out -Recurse -Force
        }
    } catch { $cleanupFailures.Add($_.Exception.Message) }
    $preserve = $false
    if ($mayDetach -and $workerStarted) {
        try {
            $nativeReceipt = Get-Content -LiteralPath (Join-Path $work 'result/receipt.json') -Raw | ConvertFrom-Json
            $preserve = $nativeReceipt.handoffCleanupSafe -eq $false
        } catch { $preserve = $true }
        if ($preserve) { $cleanupFailures.Add('Detached updater exit unconfirmed; owned profile and workspace retained until the hosted runner is recycled.') }
    }
    try {
        if ($account -and !$preserve) {
            # Kill only fixture-owned processes before deleting the temporary profile.
            $owner = $account.SID.Value
            Get-CimInstance Win32_Process | Where-Object { $_.ExecutablePath -and
                ($_.ExecutablePath -like "$work\*" -or $_.Name -in @('Sidravia.exe','sidraviad.exe','sidraviactl.exe','powershell.exe','python.exe')) } |
                ForEach-Object {
                    $processOwner = Invoke-CimMethod -InputObject $_ -MethodName GetOwnerSid
                    if ($processOwner.ReturnValue -eq 0 -and $processOwner.Sid -eq $owner) {
                        $null = Invoke-CimMethod -InputObject $_ -MethodName Terminate
                    }
                }
            $profile = Get-CimInstance Win32_UserProfile -Filter "SID='$owner'"
            try {
                if ($profile) {
                    $deadline = [DateTime]::UtcNow.AddSeconds(10)
                    while ($profile.Loaded -and [DateTime]::UtcNow -lt $deadline) {
                        Start-Sleep -Milliseconds 250
                        $profile = Get-CimInstance Win32_UserProfile -Filter "SID='$owner'"
                    }
                    if ($profile) { Remove-CimInstance -InputObject $profile }
                }
            } finally { Remove-LocalUser -SID $owner }
        }
    } catch { $cleanupFailures.Add($_.Exception.Message) }
    try {
        if (!$preserve -and (Get-NetFirewallRule -Name $rule -ErrorAction SilentlyContinue)) {
            Remove-NetFirewallRule -Name $rule
        }
    } catch { $cleanupFailures.Add($_.Exception.Message) }
    $aclReclaimed = $false
    try {
        if (!$preserve) {
            if ($wincredFixture) {
                Restore-WinCredFixtureAccess
                $aclReclaimed = $true
            }
            Remove-Item -LiteralPath $work -Recurse -Force
        }
    } catch { $cleanupFailures.Add($_.Exception.Message) }
    $profileAbsent = !$sid -or !(Get-CimInstance Win32_UserProfile -Filter "SID='$sid'")
    $cleanup = @{profileAbsent=$profileAbsent; accountAbsent=!(Get-LocalUser -Name $userName -ErrorAction SilentlyContinue)
        firewallAbsent=!(Get-NetFirewallRule -Name $rule -ErrorAction SilentlyContinue)
        workspaceAbsent=!(Test-Path -LiteralPath $work); failures=$cleanupFailures}
    if ($wincredFixture) { $cleanup.workspaceAclReclaimed = $aclReclaimed }
    $cleanup.status = if ($cleanup.profileAbsent -and $cleanup.accountAbsent -and $cleanup.firewallAbsent -and $cleanup.workspaceAbsent -and !$cleanupFailures.Count) {
        'passed'
    } else { 'failed' }
    $cleanup | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $out 'cleanup.json') -Encoding UTF8
    if ($cleanup.status -ne 'passed') { throw 'The ordinary-user fixture cleanup was not confirmed.' }
}
