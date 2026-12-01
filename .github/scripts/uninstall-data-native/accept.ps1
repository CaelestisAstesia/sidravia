param(
    [Parameter(Mandatory)][string]$Package,
    [Parameter(Mandatory)][string]$Evidence,
    [string]$RollbackPackage,
    [string]$UpgradePackage
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$packagePath = (Resolve-Path $Package).Path
$receipt = Get-Content -Raw "$packagePath.json" | ConvertFrom-Json
if ((Get-FileHash $packagePath -Algorithm SHA256).Hash.ToLowerInvariant() -ne $receipt.sha256) {
    throw 'MSI digest does not match the producer receipt'
}
$evidencePath = (New-Item -ItemType Directory -Path $Evidence).FullName
$id = [Guid]::NewGuid().ToString('N')
$name = 'sdcl-' + $id.Substring(0, 12)
$password = ConvertTo-SecureString ($id + 'z9!') -AsPlainText -Force
$work = Join-Path $env:PUBLIC "SidraviaCleanup-$id"
$rule = "Sidravia-Cleanup-$id"
$null = New-Item -ItemType Directory -Path $work
Copy-Item $packagePath (Join-Path $work 'candidate.msi')
if ($RollbackPackage) {
    $rollbackPath = (Resolve-Path $RollbackPackage).Path
    $rollbackHash = (Get-Content -Raw "$rollbackPath.sha256").Trim()
    if ((Get-FileHash $rollbackPath -Algorithm SHA256).Hash.ToLowerInvariant() -ne $rollbackHash) {
        throw 'Rollback fixture digest does not match its supplied checksum'
    }
    Copy-Item $rollbackPath (Join-Path $work 'rollback-fixture.msi')
}
if ($UpgradePackage) {
    $upgradePath = (Resolve-Path $UpgradePackage).Path
    if ((Get-FileHash $upgradePath -Algorithm SHA256).Hash.ToLowerInvariant() -ne
        'cf93ec3ff8cdad17455ab30fcff91639e9caebe858272d29b649c42b81b5905f') {
        throw 'Upgrade fixture digest does not match the independently verified MSI'
    }
    Copy-Item $upgradePath (Join-Path $work 'upgrade-fixture.msi')
}
Copy-Item "$PSScriptRoot/ordinary-user.ps1" $work
$account = New-LocalUser -Name $name -Password $password -Description 'Disposable Sidravia MSI cleanup fixture'
try {
    Add-LocalGroupMember -SID 'S-1-5-32-545' -Member $account
    $sid = $account.SID.Value
    icacls.exe $work /grant "*${sid}:(OI)(CI)M" | Out-Null
    $firewall = @{
        Name=$rule; DisplayName=$rule; Direction='Outbound'; Action='Block'; Profile='Any'
        LocalUser="D:(A;;CC;;;$sid)"
        RemoteAddress=@('0.0.0.0-126.255.255.255','128.0.0.0-255.255.255.255',
                        '::2-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff')
    }
    New-NetFirewallRule @firewall | Out-Null
    $active = Get-NetFirewallRule -PolicyStore ActiveStore -Name $rule
    if ($active.Action -ne 'Block' -or $active.Enabled -ne 'True' -or
        ($active | Get-NetFirewallSecurityFilter).LocalUser -notlike "*$sid*") {
        throw 'Disposable-user outbound restriction is unavailable'
    }
    $credential = [PSCredential]::new("$env:COMPUTERNAME\$name", $password)
    $powershell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
    $process = Start-Process -FilePath $powershell -ArgumentList @(
        '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass',
        '-File', ('"' + (Join-Path $work 'ordinary-user.ps1') + '"')
    ) -WorkingDirectory $work -Credential $credential -LoadUserProfile -PassThru
    try {
        if (!$process.WaitForExit(420000)) {
            $process.Kill($true)
            throw 'Native MSI cleanup acceptance timed out'
        }
        if ($process.ExitCode -ne 0) {
            throw "Native MSI cleanup acceptance failed with exit $($process.ExitCode)"
        }
    } finally {
        $process.Dispose()
    }
} finally {
    Get-ChildItem -LiteralPath $work -File | Where-Object { $_.Extension -in '.log','.json' } |
        Copy-Item -Destination $evidencePath
    Remove-NetFirewallRule -Name $rule -ErrorAction SilentlyContinue
    Remove-LocalUser -Name $name
}
