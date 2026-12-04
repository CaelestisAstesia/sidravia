param(
    [Parameter(Mandatory)][string]$RuntimePath,
    [Parameter(Mandatory)][ValidateSet('network.interfaces','session.list','session.startConfiguration')][string]$Method,
    [ValidateSet('fixture-wincred')][string]$ConfigurationId
)

# Read the same authenticated IPC used by the x64 recovery lane.
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$info = Get-Content -LiteralPath $RuntimePath -Raw -Encoding UTF8 | ConvertFrom-Json
$endpoint = [Uri]$info.endpoint
if ($endpoint.Scheme -cne 'ws' -or $endpoint.Host -cne '127.0.0.1' -or $endpoint.AbsolutePath -cne '/ipc') {
    throw 'native_recovery_ipc_endpoint_not_loopback'
}
$socket = [Net.WebSockets.ClientWebSocket]::new()
$socket.Options.SetRequestHeader('Authorization', "Bearer $($info.token)")
$socket.Options.SetRequestHeader('Sidravia-Build-ID', $info.buildId)
$deadline = [Threading.CancellationTokenSource]::new(4000)
$stream = [IO.MemoryStream]::new()
try {
    $socket.ConnectAsync($endpoint, $deadline.Token).GetAwaiter().GetResult() | Out-Null
    $payload = @{}
    if ($Method -eq 'session.startConfiguration') {
        if (!$ConfigurationId) { throw 'native_fixture_configuration_id_required' }
        $payload['configurationId'] = $ConfigurationId
    }
    $request = @{kind='request'; id='release-recovery'; method=$Method; payload=$payload} | ConvertTo-Json -Compress
    $message = [Text.Encoding]::UTF8.GetBytes($request)
    $socket.SendAsync([ArraySegment[byte]]::new($message), [Net.WebSockets.WebSocketMessageType]::Text,
                      $true, $deadline.Token).GetAwaiter().GetResult() | Out-Null
    $bytes = [byte[]]::new(4096)
    do {
        $frame = $socket.ReceiveAsync([ArraySegment[byte]]::new($bytes), $deadline.Token).GetAwaiter().GetResult()
        if ($frame.MessageType -ne [Net.WebSockets.WebSocketMessageType]::Text -or $stream.Length + $frame.Count -gt 262144) {
            throw 'native_recovery_ipc_receipt_invalid'
        }
        $stream.Write($bytes, 0, $frame.Count)
    } until ($frame.EndOfMessage)
    $response = [Text.Encoding]::UTF8.GetString($stream.ToArray()) | ConvertFrom-Json
    if ($response.id -cne 'release-recovery') { throw 'native_recovery_ipc_wrong_response_id' }
    if ($Method -eq 'session.startConfiguration') {
        $response | ConvertTo-Json -Depth 16 -Compress
    } else {
        if ($response.ok -ne $true) { throw 'native_recovery_ipc_rejected' }
        $response.result | ConvertTo-Json -Depth 16 -Compress
    }
} finally {
    $stream.Dispose()
    $deadline.Dispose()
    $socket.Dispose()
}
