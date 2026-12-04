# Dot-sourced by the stock ZIP verifier, in the disposable ordinary-user desktop.
function Read-PeerJson([string]$Path) {
    $stream = [IO.File]::Open($Path, 'Open', 'Read', [IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete)
    $reader = [IO.StreamReader]::new($stream)
    try { $reader.ReadToEnd() | ConvertFrom-Json } finally { $reader.Dispose() }
}

function Packet-Counts([string]$Case) {
    Read-PeerJson (Join-Path $PSScriptRoot "result/$Case/business-packets.json")
}

function Assert-NoPackets([string]$Case) {
    $counts = Packet-Counts $Case
    if ($counts.login -or $counts.keepalive -or $counts.logout) {
        throw "unexpected_packets_for_${Case}_profile"
    }
}

function Read-LogoutOutcomes([string]$SessionId) {
    $sessionField = '\bsession_id=' + [regex]::Escape($SessionId) + '(?:\s|$)'
    foreach ($file in (Get-ChildItem -LiteralPath (Join-Path $state 'logs') -Filter 'sidraviad-*.log' -File)) {
        foreach ($line in (Get-Content -LiteralPath $file.FullName -Encoding UTF8)) {
            if ($line -cnotmatch '\bevent=protocol_exchange_outcome(?:\s|$)' -or
                $line -cnotmatch '\bphase=logout(?:\s|$)' -or $line -cnotmatch $sessionField) { continue }
            if ($line -cnotmatch '\boutcome=([a-z_]+)(?:\s|$)') { throw 'stock_logout_debug_outcome_missing' }
            $outcome = $Matches[1]
            if ($line -cnotmatch '\blength=([0-9]+)(?:\s|$)') { throw 'stock_logout_debug_length_missing' }
            @{event='protocol_exchange_outcome'; phase='logout'; outcome=$outcome; length=[int]$Matches[1]; sessionId=$SessionId;
                file=$file.Name}
        }
    }
}

function Invoke-OwnedChoice([string]$Name, [bool]$Prefix = $false) {
    Wait-Observed {
        if ($gui.HasExited) { throw 'stock_gui_closed_before_accessibility_action' }
        $report.ui.lastNames = @(Read-OwnedControls $gui | Where-Object { $_.Name -cnotmatch '"capturedAt"\s*:' } |
            Select-Object -First 50 -ExpandProperty Name)
        [StockFlutterAccessibility]::InvokeNamed($gui.MainWindowHandle, [uint32]$gui.Id, $Name, $Prefix)
    } "stock_gui_accessibility_action_unavailable: $Name"
}

function Test-OwnedLabel([string]$Name) {
    $report.ui.lastNames = @(Read-OwnedControls $gui | Where-Object { $_.Name -cnotmatch '"capturedAt"\s*:' } |
            Select-Object -First 50 -ExpandProperty Name)
    @($report.ui.lastNames | Where-Object { $_.Contains($Name) }).Count -gt 0
}

function Test-OwnedUdp([int]$Port, [int]$DaemonPid) {
    $rows = & "$env:SystemRoot/System32/netstat.exe" -ano -p UDP
    if ($LASTEXITCODE -ne 0) { throw 'native_socket_observation_unavailable' }
    @($rows -match "^\s*UDP\s+127\.0\.0\.1:$Port\s+\S+\s+$DaemonPid\s*$").Count -eq 1
}

$peer = $null
$peerStartup = [Diagnostics.ProcessStartInfo]::new()
$peerStartup.FileName = $Python
$peerStartup.Arguments = '"{0}" "{1}"' -f (Join-Path $PSScriptRoot 'stock-peer.py'), (Join-Path $PSScriptRoot 'result')
$peerStartup.WorkingDirectory = $PSScriptRoot
$peerStartup.UseShellExecute = $false
$peerStartup.CreateNoWindow = $true
$peerStartup.RedirectStandardInput = $true
try {
    $report.phase = 'two-loopback-peers'
    if ($Mode -ceq 'diagnostics') { Write-Host ('fixture phase ' + $report.phase) }
    $peer = [Diagnostics.Process]::Start($peerStartup)
    $peerPorts = Join-Path $PSScriptRoot 'result/peer-ports.json'
    Wait-Observed {
        if ($peer.HasExited) { throw 'stock_synthetic_peer_exited_early' }
        Test-Path -LiteralPath $peerPorts
    } 'two_synthetic_peers_not_ready'
    $ports = Read-PeerJson $peerPorts
    if ($ports.first -le 0 -or $ports.second -le 0 -or $ports.first -eq $ports.second) {
        throw 'synthetic_peer_ports_are_not_distinct'
    }
    $override = Join-Path $state 'synthetic-override.json'
    '{"schemaVersion":1,"reportedMAC":"02:00:00:00:00:01"}' |
        Set-Content -LiteralPath $override -Encoding ASCII
    $profiles = Join-Path $state 'institution-profiles'
    foreach ($case in 'first','second') {
        $profile = Get-Content -LiteralPath (Join-Path $profiles 'jlu-experimental.json') -Raw -Encoding UTF8 | ConvertFrom-Json
        $profile.institutionProfileId = "stock-$case"
        $profile.displayName = "Loopback profile $case"
        $profile.PSObject.Properties.Remove('announcement')
        $protocol = $profile.institutionProtocolConfiguration
        $protocol.PSObject.Properties.Remove('serverFallbackIPv4')
        $protocol.serverAddress = '127.0.0.1'
        $protocol.serverPort = $ports.$case
        $protocol.localPort = @{mode='system_assigned'}
        [IO.File]::WriteAllText((Join-Path $profiles "stock-$case.json"), ($profile | ConvertTo-Json -Depth 15))
    }

    $report.phase = 'normal-ctl-seeds-two-saved-configurations'
    if ($Mode -ceq 'diagnostics') { Write-Host ('fixture phase ' + $report.phase) }
    & $ctl daemon start --log-level debug | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'stock_ctl_ordinary_start_failed' }
    $canStop = $true
    Wait-Observed { Test-Path -LiteralPath $runtime } 'stock_ordinary_runtime_not_ready'
    $info = Read-PeerJson $runtime
    $daemon = Get-Process -Id $info.pid
    $network = Invoke-NativeAcceptanceIpc $info 'network.interfaces'
    $adapters = @($network.interfaces | Where-Object {
        @($_.ipv4Assignments | Where-Object { $_.address -ceq '127.0.0.1' -and $_.explicitBindable }).Count -eq 1
    })
    if ($adapters.Count -ne 1) { throw 'native_explicit_loopback_adapter_not_unique' }
    $interface = $adapters[0].interfaceId
    foreach ($case in 'first','second') {
        $label = if ($case -ceq 'first') { 'First fixture' } else { 'Second fixture' }
        'fictional-only' | & $ctl config create --id "stock-$case" --name $label --profile "stock-$case" `
            --username "fictional-$case" --password-stdin --password-storage plaintext --allow-insecure-storage `
            --auto-reconnect=false --interface-id $interface --local-ipv4 127.0.0.1 --protocol-override-file $override |
            Out-Null
        if ($LASTEXITCODE -ne 0) { throw "stock_ctl_create_failed: $case" }
    }
    $saved = Invoke-NativeAcceptanceIpc $info 'configuration.list'
    if (@($saved.configurations).Count -ne 2 -or
        @($saved.configurations | Where-Object { $_.configurationId -cin @('stock-first','stock-second') }).Count -ne 2) {
        throw 'stock_ctl_did_not_save_both_fixture_configurations'
    }
    $report.savedConfigurationIds = @($saved.configurations.configurationId)
    & $ctl daemon stop | Out-Null
    if ($LASTEXITCODE -ne 0 -or !$daemon.WaitForExit(12000) -or (Test-Path -LiteralPath $runtime)) {
        throw 'stock_seed_daemon_did_not_exit_cleanly'
    }
    $canStop = $false

    $report.phase = 'stock-ui-chooses-second-without-starting'
    if ($Mode -ceq 'diagnostics') { Write-Host ('fixture phase ' + $report.phase) }
    $gui = Start-Process -FilePath $app -ArgumentList @('--skip-auto-login','--start-visible') -PassThru
    if ($gui.Path -ine $app -or $gui.SessionId -ne $session) { throw 'stock_gui_process_identity_mismatch' }
    $report.ui = @{transport='Windows MSAA IAccessible'; guiPid=$gui.Id}
    Wait-Observed {
        if ($gui.HasExited) { throw 'stock_gui_closed_before_desktop_daemon_started' }
        Test-Path -LiteralPath $runtime
    } 'stock_gui_desktop_runtime_not_ready'
    $info = Read-PeerJson $runtime
    $daemon = Get-Process -Id $info.pid
    $canStop = $true
    $birth = $daemon.StartTime.ToFileTimeUtc()
    $runtimeSha = LocalSha $runtime
    Assert-OwnedGeneration $daemon $birth $runtimeSha $gui.Id
    $status = Invoke-NativeAcceptanceIpc $info 'daemon.status'
    if ($status.mode -cne 'desktop' -or $status.sessionMode -ceq 'multi' -or $status.pid -ne $daemon.Id -or
        $status.desktopOwnerPid -ne $gui.Id -or $status.productVersion -cne $version -or $status.buildId -cne $build) {
        throw 'stock_gui_did_not_own_the_expected_ordinary_daemon'
    }
    if ($status.logLevel -cne 'debug') { throw 'stock_ordinary_daemon_debug_logging_unavailable' }
    Invoke-OwnedChoice '选择配置'
    Wait-Observed { Test-OwnedLabel 'First fixture' } 'first_saved_configuration_not_visible_in_picker'
    Invoke-OwnedChoice 'Second fixture' $true
    Wait-Observed { Test-OwnedLabel '已选择' } 'stock_gui_did_not_display_chosen_configuration'
    $before = Invoke-NativeAcceptanceIpc $info 'session.list'
    if (@($before.sessions | Where-Object { $null -ne $_ }).Count) { throw 'selection_started_a_session_before_confirmation' }
    Assert-NoPackets 'first'
    Assert-NoPackets 'second'
    $report.ui.selectedBeforeConfirmation = 'Second fixture'
    $report.ui.startedOnlyAfterConfirmation = $true

    $report.phase = 'stock-ui-connects-only-selected-configuration'
    if ($Mode -ceq 'diagnostics') { Write-Host ('fixture phase ' + $report.phase) }
    Invoke-OwnedChoice '连接'
    Wait-Observed {
        $list = Invoke-NativeAcceptanceIpc $info 'session.list'
        $report.lastSessions = @($list.sessions | Where-Object { $null -ne $_ } |
            Select-Object configurationId,state,stateReason,protocolSocket)
        $report.lastSessions.Count -eq 1 -and $report.lastSessions[0].state -ceq 'authenticated'
    } 'stock_selected_configuration_did_not_authenticate' 35
    $list = Invoke-NativeAcceptanceIpc $info 'session.list'
    $connected = $list.sessions[0]
    $socketPort = $connected.protocolSocket.localEndpoint.port
    if ($connected.configurationId -cne 'stock-second' -or $connected.accountName -cne 'fictional-second' -or
        $connected.protocolSocket.state -cne 'open' -or $connected.protocolSocket.remoteEndpoint.address -cne '127.0.0.1' -or
        $connected.protocolSocket.remoteEndpoint.port -ne $ports.second -or
        $connected.protocolSocket.localEndpoint.address -cne '127.0.0.1' -or !(Test-OwnedUdp $socketPort $daemon.Id)) {
        throw 'stock_authenticated_session_or_socket_did_not_belong_to_the_selected_fixture'
    }
    Wait-Observed { (Packet-Counts 'second').keepalive -ge 2 } 'selected_peer_did_not_observe_keepalive' 42
    if ((Packet-Counts 'second').login -ne 1) { throw 'selected_peer_did_not_receive_exactly_one_login' }
    Assert-NoPackets 'first'
    Wait-Observed { Test-OwnedLabel '已连接' } 'stock_gui_connected_status_not_visible'
    Assert-OwnedGeneration $daemon $birth $runtimeSha $gui.Id
    $report.connected = @{sessionId=$connected.sessionId; configurationId=$connected.configurationId;
        accountName=$connected.accountName; peerPort=$ports.second; daemonPid=$daemon.Id; localPort=$socketPort;
        uiStatus='已连接'; socketObservedByOS=$true; singleDaemon=$true}

    if (@(Read-LogoutOutcomes $connected.sessionId).Count) { throw 'stock_logout_started_before_disconnect' }
    $selectedAckPath = Join-Path $PSScriptRoot 'result/second/logout-ack.json'
    $unselectedAckPath = Join-Path $PSScriptRoot 'result/first/logout-ack.json'
    if ((Test-Path -LiteralPath $selectedAckPath) -or (Test-Path -LiteralPath $unselectedAckPath)) {
        throw 'stock_fixture_sent_logout_ack_before_disconnect'
    }

    if ($Mode -ceq 'diagnostics') {
        . (Join-Path $PSScriptRoot 'check-diagnostics.ps1')
        Open-DiagnosticsWithActiveSession
    }
    $report.phase = 'stock-ui-disconnects-and-releases-selected-socket'
    if ($Mode -ceq 'diagnostics') { Write-Host ('fixture phase ' + $report.phase) }
    if ($Mode -ceq 'diagnostics') {
        & $ctl auth stop $connected.sessionId | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'stock_diagnostics_fixture_session_stop_failed' }
    } else {
        Invoke-OwnedChoice '断开连接'
    }
    Wait-Observed {
        $list = Invoke-NativeAcceptanceIpc $info 'session.list'
        $list.sessions.Count -eq 1 -and $list.sessions[0].sessionId -ceq $connected.sessionId -and
            $list.sessions[0].state -ceq 'suspended' -and $list.sessions[0].protocolSocket.state -cne 'open'
    } 'stock_selected_session_did_not_suspend'
    Wait-Observed { (Packet-Counts 'second').logout -eq 1 } 'selected_peer_did_not_observe_one_fixture_logout'
    Wait-Observed { !(Test-OwnedUdp $socketPort $daemon.Id) } 'stock_gui_disconnect_retained_udp_socket'
    if ($Mode -cne 'diagnostics') {
        Wait-Observed { Test-OwnedLabel '未连接' } 'stock_gui_disconnected_status_not_visible'
    }
    Assert-NoPackets 'first'
    Assert-OwnedGeneration $daemon $birth $runtimeSha $gui.Id
    $report.disconnected = @{sessionSuspended=$true; socketReleased=$true}
    if ($Mode -cne 'diagnostics') { $report.disconnected.uiStatus = '未连接' }
    $report.packets = @{selected=(Packet-Counts 'second'); unselected=(Packet-Counts 'first')}

    $report.phase = 'stock-daemon-accepts-selected-peer-logout-ack'
    if ($Mode -ceq 'diagnostics') { Write-Host ('fixture phase ' + $report.phase) }
    Wait-Observed { Test-Path -LiteralPath $selectedAckPath } 'stock_peer_logout_ack_send_not_observed'
    $peerAck = Read-PeerJson $selectedAckPath
    $report.logoutAck = @{scopedToSyntheticPeer=$true; peer=$peerAck; daemonDebugOutcomes=@()}
    if ($peerAck.count -ne 1 -or $peerAck.opcode -ne 4 -or $peerAck.size -le 0 -or
        $peerAck.sent -ne $peerAck.size -or $peerAck.localPort -ne $ports.second -or
        $peerAck.destinationPort -ne $socketPort -or (Test-Path -LiteralPath $unselectedAckPath)) {
        throw 'stock_peer_logout_ack_send_mismatch'
    }
    Wait-Observed {
        $report.logoutAck.daemonDebugOutcomes = @(Read-LogoutOutcomes $connected.sessionId)
        @($report.logoutAck.daemonDebugOutcomes | Where-Object {
            $_.outcome -ceq 'accepted' -and $_.length -eq $peerAck.sent
        }).Count -eq 1
    } 'stock_daemon_logout_ack_not_accepted' 6

    if ($Mode -ceq 'diagnostics') { Verify-StockDiagnostics }
    $report.phase = 'normal-close-cleans-up-gui-owned-daemon'
    if ($Mode -ceq 'diagnostics') { Write-Host ('fixture phase ' + $report.phase) }
    if (!$gui.CloseMainWindow() -or !$gui.WaitForExit(12000) -or $gui.ExitCode -ne 0 -or !$daemon.WaitForExit(12000)) {
        throw 'stock_gui_normal_close_or_owned_daemon_exit_failed'
    }
    Wait-Observed { !(Test-Path -LiteralPath $runtime) } 'stock_gui_left_an_owned_runtime_after_normal_close'
    $running = @(Get-CimInstance Win32_Process -Filter "Name = 'sidraviad.exe'" |
        Where-Object { $_.ExecutablePath -ieq $daemonPath -and $_.SessionId -eq $session })
    if ($running.Count -or (Test-OwnedUdp $socketPort $daemon.Id)) { throw 'stock_gui_close_left_a_daemon_or_its_socket' }
    $canStop = $false
    $report.runtimeCleanup = 'passed'
    $report.status = if ($Mode -ceq 'diagnostics' -and @($report.diagnostics.cases | Where-Object {
        $_.status -cne 'passed'
    }).Count) { 'partial' } else { 'passed' }
} finally {
    if ($peer) {
        try {
            if (!$peer.HasExited) {
                $peer.StandardInput.WriteLine('stop')
                if (!$peer.WaitForExit(5000)) {
                    $peer.Kill()
                    $null = $peer.WaitForExit(5000)
                    throw 'synthetic_peers_did_not_stop'
                }
            }
            if ($peer.ExitCode -ne 0) { throw 'synthetic_peer_exit_or_port_cleanup_failed' }
            $report.loopbackPeerCleanup = 'passed'
        } finally { $peer.Dispose() }
    }
}
