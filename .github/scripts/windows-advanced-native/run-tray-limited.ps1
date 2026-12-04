param(
    [Parameter(Mandatory)][string]$Fixtures,
    [Parameter(Mandatory)][string]$Probe,
    [Parameter(Mandatory)][string]$Evidence
)
$ErrorActionPreference = 'Stop'
if ($env:RUNNER_ENVIRONMENT -cne 'github-hosted' -or $env:PROCESSOR_ARCHITECTURE -cne 'AMD64') {
    throw 'This operation requires a disposable native GitHub runner.'
}
$id = 'sidravia-tray-' + [Guid]::NewGuid().ToString('N')
$work = (New-Item -ItemType Directory -Path (Join-Path $env:RUNNER_TEMP $id)).FullName
$out = (New-Item -ItemType Directory -Path $Evidence).FullName
$names = @('Sidravia.exe','sidraviad.exe','sidraviactl.exe')
$paths = @($names | ForEach-Object { Join-Path $work ("stock-portable/" + $_) })
$paths += Join-Path $work 'tray-menu.exe'
$paths = @($paths | ForEach-Object { [IO.Path]::GetFullPath($_).Replace('/','\') })
$registered = $false
try {
    $null = New-Item -ItemType Directory -Path (Join-Path $work 'result')
    Copy-Item -LiteralPath (Resolve-Path $Fixtures).Path -Destination (Join-Path $work 'fixtures') -Recurse
    Copy-Item -LiteralPath (Resolve-Path $Probe).Path -Destination (Join-Path $work 'tray-menu.exe')
    Copy-Item -LiteralPath "$PSScriptRoot/tray-preflight.ps1","$PSScriptRoot/windows_native_ipc.ps1" -Destination $work
    foreach ($script in 'check-advanced.ps1','check-tray.ps1') {
        Get-Content -LiteralPath (Join-Path $PSScriptRoot $script) -Raw -Encoding UTF8 |
            Set-Content -LiteralPath (Join-Path $work $script) -Encoding utf8BOM
    }
    foreach ($path in $paths) {
        $null = New-NetFirewallRule -Name "$id-$(Split-Path -Leaf $path)" -Group $id -DisplayName "$id-$(Split-Path -Leaf $path)" `
            -Program $path -Direction Outbound -Action Block -Profile Any `
            -RemoteAddress @('0.0.0.0-126.255.255.255','128.0.0.0-255.255.255.255','::2-ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff')
    }
    if (@(Get-NetFirewallRule -Group $id -PolicyStore ActiveStore | Where-Object {
        $_.Enabled -eq 'True' -and $_.Action -eq 'Block'
    }).Count -ne $paths.Count) { throw 'Stock tray outbound network is not constrained.' }
    $entry = @'
$ErrorActionPreference = 'Stop'
try {
    & (Join-Path $PSScriptRoot 'check-advanced.ps1') -Mode tray
    exit 0
} catch {
    $_ | Out-String | Set-Content -LiteralPath (Join-Path $PSScriptRoot 'result/runner.stderr') -Encoding UTF8
    exit 1
}
'@
    $launcher = Join-Path $work 'run.ps1'
    $entry | Set-Content -LiteralPath $launcher -Encoding utf8BOM
    $restrictedEntry = @'
$ErrorActionPreference = 'Stop'
$log = Join-Path $PSScriptRoot 'result/restricted-launch.log'
& (Join-Path $PSScriptRoot 'tray-menu.exe') --restricted-script (Join-Path $PSScriptRoot 'run.ps1') *> $log
exit $LASTEXITCODE
'@
    $restrictedLauncher = Join-Path $work 'launch-restricted.ps1'
    $restrictedEntry | Set-Content -LiteralPath $restrictedLauncher -Encoding utf8BOM
    $powershell = "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
    $user = [Security.Principal.WindowsIdentity]::GetCurrent().Name
    $action = New-ScheduledTaskAction -Execute $powershell -Argument "-NoProfile -NonInteractive -ExecutionPolicy Bypass -File `"$restrictedLauncher`"" -WorkingDirectory $work
    $principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
    $settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Minutes 3)
    $null = Register-ScheduledTask -TaskName $id -Action $action -Principal $principal -Settings $settings
    $registered = $true
    Start-ScheduledTask -TaskName $id
    $deadline = [DateTime]::UtcNow.AddSeconds(145)
    do {
        $info = Get-ScheduledTaskInfo -TaskName $id
        $state = (Get-ScheduledTask -TaskName $id).State
        if ($state -ne 'Running' -and $info.LastRunTime.Year -ge 2020) { break }
        Start-Sleep -Milliseconds 250
    } while ([DateTime]::UtcNow -lt $deadline)
    if ($state -eq 'Running' -or $info.LastRunTime.Year -lt 2020 -or $info.LastTaskResult -ne 0 -or
        !(Test-Path -LiteralPath (Join-Path $work 'result/receipt.json'))) {
        throw "Stock tray limited desktop task failed or timed out: $($info.LastTaskResult)"
    }
} finally {
    $failures = [Collections.Generic.List[string]]::new()
    try {
        Copy-Item -Path "$work/result/*" -Destination $out -Recurse -Force
    } catch { $failures.Add($_.Exception.Message) }
    try {
        if ($registered) {
            Stop-ScheduledTask -TaskName $id
            Unregister-ScheduledTask -TaskName $id -Confirm:$false
        }
        Get-CimInstance Win32_Process |
            Where-Object { $_.ExecutablePath -and $paths -contains $_.ExecutablePath } |
            ForEach-Object { $null = Invoke-CimMethod -InputObject $_ -MethodName Terminate }
    } catch { $failures.Add($_.Exception.Message) }
    try {
        Get-NetFirewallRule -Group $id -ErrorAction SilentlyContinue | Remove-NetFirewallRule
        Remove-Item -LiteralPath $work -Recurse -Force
    } catch { $failures.Add($_.Exception.Message) }
    @{
        status=$(if ($failures.Count) { 'failed' } else { 'passed' })
        ownedWorkspaceAbsent=!(Test-Path -LiteralPath $work)
        scheduledTaskAbsent=!(Get-ScheduledTask -TaskName $id -ErrorAction SilentlyContinue)
        firewallRulesAbsent=!(Get-NetFirewallRule -Group $id -ErrorAction SilentlyContinue)
        failures=@($failures.ToArray())
    } | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $out 'cleanup.json') -Encoding UTF8
    if ($failures.Count) { throw 'Failed to clean up the stock tray fixture.' }
}
