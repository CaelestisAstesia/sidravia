[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$LoopbackTool,
    [Parameter(Mandatory)][string]$ObserverTest,
    [Parameter(Mandatory)][string]$OutputDirectory
)
$ErrorActionPreference = 'Stop'
$dir = New-Item -ItemType Directory -Path $OutputDirectory
$marker = Join-Path $dir.FullName 'owned-device.txt'
$id = $null
$probe = $null
$ip = '192.0.2.41'
$route = '192.0.2.200/32'

function Write-Receipt([string]$Kind, $Value) {
    $line = [ordered]@{kind=$Kind; unix_ms=[DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds(); result=$Value} |
        ConvertTo-Json -Depth 8 -Compress
    Add-Content -LiteralPath (Join-Path $dir.FullName 'observations.jsonl') -Value $line
    Write-Output $line
}

function Assert-OwnedIsolatedAdapter {
    $pnp = Get-PnpDevice -InstanceId $id -PresentOnly
    $adapters = @(Get-CimInstance Win32_NetworkAdapter | Where-Object { $_.PNPDeviceID -ieq $id })
    if ($pnp.InstanceId -ine $id -or $adapters.Count -ne 1 -or
        $adapters[0].InterfaceIndex -ne $index -or [guid]$adapters[0].GUID -ne $guid) {
        throw 'Device, interface index and owned GUID did not agree.'
    }
    if (@(Get-NetRoute -PolicyStore ActiveStore | Where-Object {
        $_.InterfaceIndex -eq $index -and $_.DestinationPrefix -in @('0.0.0.0/0','::/0')
    }).Count -ne 0) {
        throw 'Owned interface has a default route.'
    }
}

function Read-Trace([string]$Log) {
    if (!(Test-Path -LiteralPath $Log)) { return }
    foreach ($line in Get-Content -LiteralPath $Log) {
        if ($line.StartsWith('{') -and $line.EndsWith('}')) {
            $line | ConvertFrom-Json
        }
    }
}

function Wait-Trace([string]$Log, [int]$Milliseconds, [scriptblock]$Predicate) {
    $watch = [Diagnostics.Stopwatch]::StartNew()
    do {
        $found = Read-Trace $Log | Where-Object $Predicate | Select-Object -First 1
        if ($null -ne $found) { return $found }
        if ($probe.HasExited) { throw "Probe exited early with code $($probe.ExitCode)." }
        Start-Sleep -Milliseconds 50
    } while ($watch.ElapsedMilliseconds -lt $Milliseconds)
}

function Read-Dns {
    @((Get-DnsClientServerAddress -InterfaceIndex $index -AddressFamily IPv4).ServerAddresses |
        Where-Object { $_ })
}

function Record-Snapshot([string]$Name, [long]$Start, $Record, [string]$Mode) {
    $matched = $null -ne $Record
    Write-Receipt $Name ([ordered]@{
        mode=$Mode
        matched=$matched
        snapshot_ms=if ($matched) { [long]$Record.unix_ms - $Start } else { $null }
        revision=if ($matched) { $Record.revision } else { $null }
    })
}

try {
    if (@(Get-NetIPAddress -AddressFamily IPv4 | Where-Object { $_.IPAddress -like '192.0.2.*' }).Count -ne 0 -or
        @(Get-NetRoute -PolicyStore ActiveStore | Where-Object { $_.DestinationPrefix -eq '192.0.2.0/24' }).Count -ne 0) {
        throw 'The documentation subnet is already present on this runner.'
    }
    & $LoopbackTool $marker
    if ($LASTEXITCODE -ne 0) { throw 'Exact owned inbox adapter creation failed.' }
    $id = (Get-Content -Raw -LiteralPath $marker).Trim()
    if ($id -notmatch '^ROOT\\SIDRAVIAOBSERVERTEST[0-9]+\\[0-9A-F]+$') {
        throw 'The created device ID did not match the owned root fixture.'
    }
    for ($attempt = 0; $attempt -lt 45; $attempt++) {
        $owned = @(Get-CimInstance Win32_NetworkAdapter |
            Where-Object { $_.PNPDeviceID -ieq $id -and $null -ne $_.GUID -and $null -ne $_.InterfaceIndex })
        if ($owned.Count -eq 1) { break }
        Start-Sleep -Milliseconds 250
    }
    if ($owned.Count -ne 1) { throw 'The new PnP device did not expose one network interface.' }
    $index = [uint32]$owned[0].InterfaceIndex
    $guid = [guid]$owned[0].GUID
    Assert-OwnedIsolatedAdapter
    $binding = @(Get-CimInstance Win32_PnPSignedDriver | Where-Object { $_.DeviceID -ieq $id })
    if ($binding.Count -ne 1 -or $binding[0].IsSigned -ne $true -or
        $binding[0].DriverProviderName -ine 'Microsoft' -or $binding[0].InfName -ine 'netloop.inf') {
        throw 'Cannot verify an inbox Microsoft-signed driver for the exact owned adapter.'
    }
    Write-Receipt 'owned_adapter' @{
        device=$id; guid=$guid; index=$index; default_routes=0
        signed=$binding[0].IsSigned; provider=$binding[0].DriverProviderName; inf=$binding[0].InfName
    }
    Set-DnsClient -InterfaceIndex $index -RegisterThisConnectionsAddress $false -UseSuffixWhenRegistering $false
    Set-NetIPInterface -InterfaceIndex $index -AddressFamily IPv4 -Dhcp Disabled -AutomaticMetric Disabled -InterfaceMetric 9999
    New-NetIPAddress -InterfaceIndex $index -IPAddress 192.0.2.40 -PrefixLength 24 -AddressFamily IPv4 -SkipAsSource $true -PolicyStore ActiveStore | Out-Null
    Assert-OwnedIsolatedAdapter
    if (@(Read-Dns).Count -ne 0) { throw 'New fixture unexpectedly inherited DNS servers.' }

    foreach ($mode in @('native', 'production')) {
        $env:SIDRAVIA_OBSERVER_ADAPTER_ID = $guid.ToString()
        $env:SIDRAVIA_OBSERVER_PROBE_MODE = $mode
        $env:SIDRAVIA_OBSERVER_PROBE_SECONDS = '32'
        $log = Join-Path $dir.FullName "$mode.jsonl"
        $probe = Start-Process -FilePath $ObserverTest -ArgumentList @(
            '-test.v','-test.run','^TestWindowsIsolatedNotificationLab$'
        ) -RedirectStandardOutput $log -RedirectStandardError (Join-Path $dir.FullName "$mode.stderr.log") -PassThru
        try {
            if (!(Wait-Trace $log 6000 { $_.kind -eq 'ready' })) { throw 'Probe did not start.' }
            Assert-OwnedIsolatedAdapter
            $start = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
            New-NetIPAddress -InterfaceIndex $index -IPAddress $ip -PrefixLength 24 -AddressFamily IPv4 -SkipAsSource $true -PolicyStore ActiveStore | Out-Null
            $snapshot = Wait-Trace $log 5500 {
                $_.kind -eq 'snapshot' -and $_.unix_ms -ge $start -and $_.ipv4 -contains "$ip/24"
            }
            Record-Snapshot 'ipv4_add' $start $snapshot $mode
            if (!$snapshot) { throw 'Address addition did not appear in a snapshot.' }
            Assert-OwnedIsolatedAdapter
            $start = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
            Remove-NetIPAddress -InterfaceIndex $index -IPAddress $ip -Confirm:$false
            $snapshot = Wait-Trace $log 5500 {
                $_.kind -eq 'snapshot' -and $_.unix_ms -ge $start -and $_.present -and $_.ipv4 -contains "192.0.2.40/24" -and $_.ipv4 -notcontains "$ip/24"
            }
            Record-Snapshot 'ipv4_remove' $start $snapshot $mode
            if (!$snapshot) { throw 'Address removal did not appear in a snapshot.' }
            if ($mode -eq 'native') {
                Start-Sleep -Milliseconds 600
                Assert-OwnedIsolatedAdapter
                $start = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
                New-NetRoute -DestinationPrefix $route -InterfaceIndex $index -NextHop 0.0.0.0 -PolicyStore ActiveStore | Out-Null
                $collected = Wait-Trace $log 3500 {
                    $_.kind -eq 'collect' -and $_.unix_ms -ge $start
                }
                Record-Snapshot 'route_add_recollection' $start $collected $mode
                if (!$collected) { throw 'Route addition did not trigger a native recollection.' }
                Start-Sleep -Milliseconds 600
                Assert-OwnedIsolatedAdapter
                $start = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
                Remove-NetRoute -DestinationPrefix $route -InterfaceIndex $index -NextHop 0.0.0.0 -PolicyStore ActiveStore -Confirm:$false
                $collected = Wait-Trace $log 3500 {
                    $_.kind -eq 'collect' -and $_.unix_ms -ge $start
                }
                Record-Snapshot 'route_remove_recollection' $start $collected $mode
                if (!$collected) { throw 'Route removal did not trigger a native recollection.' }
            }
            if (!$probe.WaitForExit(45000) -or $probe.ExitCode -ne 0 -or
                !(Read-Trace $log | Where-Object { $_.kind -eq 'cancelled' })) {
                throw 'Probe did not cancel and release its subscriptions.'
            }
            Write-Receipt 'probe_cleanup' @{mode=$mode; completed=$true}
        }
        finally {
            if (!$probe.HasExited) {
                $probe.Kill()
                $probe.WaitForExit()
            }
            $probe.Dispose()
            $probe = $null
        }
    }
    Write-Receipt 'dns_change' @{status='not_run'; reason='runner-wide resolver excludes independent DNS testing in this compartment'}
    Write-Receipt 'dhcp_renewal' @{status='not_run'; reason='loopback fixture has no independent DHCP peer'}
}
finally {
    $cleanup = & (Join-Path $PSScriptRoot 'Remove-OwnedLoopback.ps1') -Marker $marker
    if ($cleanup) {
        Add-Content -LiteralPath (Join-Path $dir.FullName 'observations.jsonl') -Value $cleanup
        Write-Output $cleanup
    }
}
