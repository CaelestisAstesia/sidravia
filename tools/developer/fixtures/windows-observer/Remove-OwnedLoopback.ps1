[CmdletBinding()]
param([Parameter(Mandatory)][string]$Marker)
$ErrorActionPreference = 'Stop'
if (!(Test-Path -LiteralPath $Marker -PathType Leaf)) { return }
$device = (Get-Content -Raw -LiteralPath $Marker).Trim()
if ($device -notmatch '^ROOT\\SIDRAVIAOBSERVERTEST[0-9]+\\[0-9A-F]+$') {
    throw 'Cleanup refuses a device ID outside the owned fixture.'
}
if (Get-PnpDevice -PresentOnly | Where-Object { $_.InstanceId -ieq $device }) {
    & pnputil.exe /remove-device $device
    if ($LASTEXITCODE -ne 0) { throw 'Could not remove the owned adapter device.' }
}
for ($attempt = 0; $attempt -lt 20; $attempt++) {
    $pnp = @(Get-PnpDevice -PresentOnly | Where-Object { $_.InstanceId -ieq $device })
    $nic = @(Get-CimInstance Win32_NetworkAdapter | Where-Object { $_.PNPDeviceID -ieq $device })
    if ($pnp.Count -eq 0 -and $nic.Count -eq 0) {
        [ordered]@{kind='adapter_cleanup'; present=$false; interface_registered=$false} | ConvertTo-Json -Compress
        return
    }
    Start-Sleep -Milliseconds 250
}
throw 'The owned adapter is still present after removal.'
