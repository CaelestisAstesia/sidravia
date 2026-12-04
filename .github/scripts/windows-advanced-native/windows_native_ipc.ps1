function Invoke-NativeAcceptanceIpc($Info, [string]$Method) {
    $endpoint = [Uri]$info.endpoint
    if ($endpoint.Scheme -cne 'ws' -or $endpoint.Host -cne '127.0.0.1' -or $endpoint.AbsolutePath -cne '/ipc') {
        throw 'native_windows_ipc_endpoint_not_loopback'
    }
    $socket = [Net.WebSockets.ClientWebSocket]::new()
    $socket.Options.SetRequestHeader('Authorization', "Bearer $($info.token)")
    $socket.Options.SetRequestHeader('Sidravia-Build-ID', $info.buildId)
    $deadline = [Threading.CancellationTokenSource]::new(4000)
    $stream = [IO.MemoryStream]::new()
    try {
        $socket.ConnectAsync($endpoint, $deadline.Token).GetAwaiter().GetResult() | Out-Null
        $request = @{kind='request'; id='release-native'; method=$Method; payload=@{}}
        $message = [Text.Encoding]::UTF8.GetBytes(($request | ConvertTo-Json -Compress))
        $socket.SendAsync([ArraySegment[byte]]::new($message), [Net.WebSockets.WebSocketMessageType]::Text,
                          $true, $deadline.Token).GetAwaiter().GetResult() | Out-Null
        $bytes = [byte[]]::new(4096)
        do {
            $frame = $socket.ReceiveAsync([ArraySegment[byte]]::new($bytes), $deadline.Token).GetAwaiter().GetResult()
            if ($frame.MessageType -ne [Net.WebSockets.WebSocketMessageType]::Text -or $stream.Length -gt 65536) {
                throw 'native_windows_ipc_receipt_invalid'
            }
            $stream.Write($bytes, 0, $frame.Count)
        } until ($frame.EndOfMessage)
        $response = [Text.Encoding]::UTF8.GetString($stream.ToArray()) | ConvertFrom-Json
        if ($response.id -cne 'release-native' -or $response.ok -ne $true) { throw 'native_windows_ipc_rejected' }
        return $response.result
    } finally {
        $stream.Dispose()
        $deadline.Dispose()
        $socket.Dispose()
    }
}
