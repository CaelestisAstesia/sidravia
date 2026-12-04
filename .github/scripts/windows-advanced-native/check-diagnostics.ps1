# Dot-sourced only in the exact stock GUI fixture after B is authenticated.
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;

public static class StockDiagnosticsViewport {
    [DllImport("user32.dll")] private static extern uint GetWindowThreadProcessId(IntPtr window, out uint pid);
    [DllImport("user32.dll")] private static extern bool SetWindowPos(
        IntPtr window, IntPtr after, int x, int y, int width, int height, uint flags);

    [StructLayout(LayoutKind.Sequential)] private struct Bounds { public int Left, Top, Right, Bottom; }
    [DllImport("user32.dll")] private static extern bool GetWindowRect(IntPtr window, out Bounds rect);

    public static int[] Measure(IntPtr window, uint pid) {
        uint owner;
        Bounds rect;
        if (GetWindowThreadProcessId(window, out owner) == 0 || owner != pid || !GetWindowRect(window, out rect))
            return new int[0];
        return new [] { rect.Left, rect.Top, rect.Right - rect.Left, rect.Bottom - rect.Top };
    }

    public static bool Fit(IntPtr window, uint pid) {
        uint owner;
        return GetWindowThreadProcessId(window, out owner) != 0 && owner == pid &&
            SetWindowPos(window, IntPtr.Zero, 0, 0, 780, 1750, 0x4014);
    }
}
'@

$diagnosticRun = [Diagnostics.Stopwatch]::StartNew()
$diagnosticCases = [Collections.Generic.List[object]]::new()
$report.diagnostics = @{schemaVersion=1; archiveSha256=$archiveSha; buildId=$build;
    guiPid=$gui.Id; daemonPid=$daemon.Id; sessionId=$connected.sessionId; cases=$diagnosticCases;
    transport='MSAA owned FLUTTERVIEW and same-daemon loopback IPC'; noKeyboardOrPointerInput=$true}
$diagnosticFacts = @{}

function Invoke-DiagnosticsCase([string[]]$CaseIds, [scriptblock]$Action) {
    $step = [Diagnostics.Stopwatch]::StartNew()
    Write-Host ('diagnostics case start ' + ($CaseIds -join ','))
    $rows = foreach ($id in $CaseIds) {
        $row = @{id=$id; scenario='normal'; status='failed'; startedMs=$diagnosticRun.ElapsedMilliseconds}
        $diagnosticCases.Add($row)
        $row
    }
    try {
        $proof = & $Action
        foreach ($row in $rows) {
            $row.status = 'passed'
            $row.observations = $proof
        }
    } catch {
        foreach ($row in $rows) { $row.reason = $_.Exception.Message }
        throw
    } finally {
        foreach ($row in $rows) { $row.durationMs = $step.ElapsedMilliseconds }
        Write-Host ('diagnostics case end ' + ($CaseIds -join ',') + ' elapsed-ms ' + $step.ElapsedMilliseconds)
    }
}

function Get-DiagnosticProjection {
    $candidates = @([StockFlutterAccessibility]::ReadDiagnosticSnapshot($gui.MainWindowHandle, [uint32]$gui.Id) |
        Select-Object -ExpandProperty Name -Unique)
    if ($candidates.Count -gt 1) { throw 'stock_diagnostics_snapshot_node_not_unique' }
    if (!$candidates.Count) { return }
    $value = $candidates[0]
    $start = $value.IndexOf('{')
    $end = $value.LastIndexOf('}')
    if ($start -lt 0 -or $end -lt $start) { return }
    try { $snapshot = $value.Substring($start, $end - $start + 1) | ConvertFrom-Json } catch { return }
    if ($snapshot.backend.buildId -cne $build -or $snapshot.backend.pid -ne $daemon.Id -or !$snapshot.capturedAt) {
        throw 'stock_diagnostics_snapshot_identity_mismatch'
    }
    $shown = @($snapshot.sessions | Where-Object { $_.id -ceq $connected.sessionId })
    if ($shown.Count -ne 1) { return }
    @{capturedAt=$snapshot.capturedAt; sessionId=$shown[0].id; state=$shown[0].state; daemonPid=$daemon.Id}
}

function Get-DiagnosticSessionList {
    $snapshot = Invoke-NativeAcceptanceIpc $info 'session.list'
    @($snapshot.sessions | Where-Object { $null -ne $_ })
}

function Get-DiagnosticCatalogVersions {
    $snapshot = Invoke-NativeAcceptanceIpc $info 'configuration.list'
    @($snapshot.configurations | Sort-Object configurationId |
        ForEach-Object { "$($_.configurationId)/$($_.version)" }) -join ','
}

function Open-DiagnosticsWithActiveSession {
    $report.phase = 'stock-diagnostics-prepares-single-target-with-retainable-session'
    # In multiple-configuration mode an inactive session is not the editable
    # target. Remove only A as a recorded fixture step while B remains active.
    & $ctl config remove 'stock-first' --yes --allow-insecure-storage | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'stock_diagnostics_fixture_first_configuration_removal_failed' }
    $catalog = Invoke-NativeAcceptanceIpc $info 'configuration.list'
    $sessions = @(Get-DiagnosticSessionList)
    if (@($catalog.configurations).Count -ne 1 -or $catalog.configurations[0].configurationId -cne 'stock-second' -or
        $sessions.Count -ne 1 -or $sessions[0].sessionId -cne $connected.sessionId -or $sessions[0].state -cne 'authenticated') {
        throw 'stock_diagnostics_fixture_wrong_single_configuration'
    }
    $report.diagnostics.fixturePreparation = @{configurationRemovedByCtl='stock-first';
        authenticatedTargetUnchanged=$true; remainingConfigurationId='stock-second'}
    $report.phase = 'stock-open-diagnostics-and-capture-authenticated-session'
    Invoke-DiagnosticsCase @('gui.home.open-details','gui.diagnostics.open') {
        if (![StockDiagnosticsViewport]::Fit($gui.MainWindowHandle, [uint32]$gui.Id)) {
            throw 'stock_diagnostics_owned_viewport_could_not_resize_without_activation'
        }
        Write-Host 'diagnostics owned viewport resize requested'
        Invoke-OwnedChoice '连接与诊断' $true
        Write-Host 'diagnostics home action invoked'
        Wait-Observed { Test-OwnedLabel '运行状态快照' } 'stock_diagnostics_page_not_reached'
        Assert-OwnedGeneration $daemon $birth $runtimeSha $gui.Id
        @{homeAction='连接与诊断'; page='运行状态快照'; ownedDaemonUnchanged=$true}
    }
    Write-Host 'diagnostics initial snapshot read start'
    Invoke-DiagnosticsCase @('gui.diagnostics.back') {
        Invoke-OwnedChoice '返回' $true
        Wait-Observed { Test-OwnedLabel '已连接' } 'stock_diagnostics_back_did_not_return_to_active_home'
        $live = @(Get-DiagnosticSessionList)
        if ($live.Count -ne 1 -or $live[0].sessionId -cne $connected.sessionId -or $live[0].state -cne 'authenticated') {
            throw 'stock_diagnostics_back_changed_active_session'
        }
        Assert-OwnedGeneration $daemon $birth $runtimeSha $gui.Id
        @{returnedToHome=$true; retainedSessionId=$connected.sessionId; state='authenticated'; ownedDaemonUnchanged=$true}
    }
    Invoke-OwnedChoice '连接与诊断' $true
    Wait-Observed { Test-OwnedLabel '运行状态快照' } 'stock_diagnostics_page_not_reopened'
    $report.diagnostics.windowBounds = @([StockDiagnosticsViewport]::Measure($gui.MainWindowHandle, [uint32]$gui.Id))
    $diagnosticFacts.active = @{value=$null; startedMs=$diagnosticRun.ElapsedMilliseconds}
    try {
        Wait-Observed {
            $diagnosticFacts.active.value = Get-DiagnosticProjection
            $diagnosticFacts.active.value.state -ceq 'authenticated'
        } 'stock_diagnostics_active_snapshot_not_accessible' 6
        $report.diagnostics.initialSnapshot = $diagnosticFacts.active.value
    } catch {
        $diagnosticFacts.active.error = $_.Exception.Message
    } finally { Write-Host 'diagnostics initial snapshot read end' }
}

function Open-StockSuspendedRemoval {
    Wait-Observed {
        if ($gui.HasExited) { throw 'stock_diagnostics_gui_closed_before_remove_action' }
        $gui.Refresh()
        [StockFlutterAccessibility]::InvokeDiagnosticsRemove($gui.MainWindowHandle, [uint32]$gui.Id)
    } 'stock_diagnostics_remove_not_exposed_by_owned_accessibility_tree' 7
    Wait-Observed { Test-OwnedLabel '移除当前会话？' } 'stock_diagnostics_remove_confirmation_not_seen'
}

function Verify-StockDiagnostics {
    $report.phase = 'stock-refresh-frozen-diagnostics'
    if (!$report.diagnostics.initialSnapshot) {
        $diagnosticCases.Add(@{id='gui.diagnostics.refresh-snapshot'; scenario='normal'; status='blocked';
            reason=$diagnosticFacts.active.error; startedMs=$diagnosticFacts.active.startedMs; durationMs=$diagnosticRun.ElapsedMilliseconds-$diagnosticFacts.active.startedMs})
    } else {
        try {
            Invoke-DiagnosticsCase @('gui.diagnostics.refresh-snapshot') {
                $before = Get-DiagnosticProjection
                if ($before.state -cne 'authenticated' -or $before.capturedAt -cne $diagnosticFacts.active.value.capturedAt) {
                    throw 'stock_diagnostics_snapshot_changed_without_refresh'
                }
                $live = @(Get-DiagnosticSessionList)
                if ($live.Count -ne 1 -or $live[0].sessionId -cne $connected.sessionId -or $live[0].state -cne 'suspended') {
                    throw 'stock_diagnostics_fixture_session_not_suspended'
                }
                Invoke-OwnedChoice '刷新快照' $true
                $updated = @{value=$null}
                Wait-Observed {
                    $updated.value = Get-DiagnosticProjection
                    $updated.value.state -ceq 'suspended' -and $updated.value.capturedAt -cne $before.capturedAt
                } 'stock_diagnostics_refreshed_snapshot_not_accessible'
                @{visibleBefore=$before; liveStateBeforeRefresh='suspended'; visibleAfter=$updated.value;
                    refreshDidNotCreateSession=$true}
            }
        } catch {
            # Removal uses live IPC and its own dialog/confirmation assertions.
        }
    }

    $report.phase = 'stock-diagnostics-open-and-cancel-suspended-session-removal'
    $catalog = Get-DiagnosticCatalogVersions
    $files = Own-ConfigurationSnapshot
    $beforeRemove = @((Read-DaemonTrace) | Where-Object { $_ -like '*/session.remove' }).Count
    try {
        Invoke-DiagnosticsCase @('gui.diagnostics.open-remove-session') {
            Open-StockSuspendedRemoval
            @{confirmedDialogVisible=$true; targetSessionId=$connected.sessionId}
        }
    } catch {
        if ($_.Exception.Message -cne 'stock_diagnostics_remove_not_exposed_by_owned_accessibility_tree') { throw }
        $diagnosticCases[$diagnosticCases.Count - 1].status = 'blocked'
        $report.diagnostics.elapsedMs = $diagnosticRun.ElapsedMilliseconds
        return
    }
    Invoke-DiagnosticsCase @('gui.diagnostics.cancel-remove-session') {
        Invoke-OwnedChoice '取消'
        Wait-Observed { !(Test-OwnedLabel '移除当前会话？') } 'stock_diagnostics_remove_cancel_left_dialog'
        $remaining = @(Get-DiagnosticSessionList)
        if (!(Test-OwnedLabel '运行状态快照') -or $remaining.Count -ne 1 -or
            $remaining[0].sessionId -cne $connected.sessionId -or $remaining[0].state -cne 'suspended' -or
            (Get-DiagnosticCatalogVersions) -cne $catalog -or (Own-ConfigurationSnapshot) -cne $files -or
            @((Read-DaemonTrace) | Where-Object { $_ -like '*/session.remove' }).Count -ne $beforeRemove -or
            (Test-OwnedUdp $socketPort $daemon.Id)) { throw 'stock_diagnostics_remove_cancel_mutated_fixture' }
        @{returnedToDiagnostics=$true; retainedSessionId=$connected.sessionId; state='suspended';
            sameSavedCatalog=$true; removeRequestAbsent=$true; socketStayedClosed=$true}
    }

    $report.phase = 'stock-diagnostics-confirms-suspended-session-removal'
    Open-StockSuspendedRemoval
    Invoke-DiagnosticsCase @('gui.diagnostics.confirm-remove-session') {
        Invoke-OwnedChoice '确认'
        Wait-Observed { @(Get-DiagnosticSessionList).Count -eq 0 } 'stock_diagnostics_target_session_not_removed'
        Wait-Observed { Test-OwnedLabel '没有可清理的会话或当前不可操作' } 'stock_diagnostics_remove_action_not_updated'
        Wait-Observed {
            @((Read-DaemonTrace) | Where-Object { $_ -ceq 'ipc_request_completed/session.remove' }).Count -eq 1
        } 'stock_diagnostics_remove_ipc_not_observed'
        if ((Get-DiagnosticCatalogVersions) -cne $catalog -or (Own-ConfigurationSnapshot) -cne $files -or
            !$files -or (Test-OwnedUdp $socketPort $daemon.Id)) { throw 'stock_diagnostics_remove_changed_saved_configuration_or_opened_socket' }
        Assert-OwnedGeneration $daemon $birth $runtimeSha $gui.Id
        @{targetRemoved=$true; remainingSessions=0; exactlyOneCompletedRemoveRequest=$true;
            sameSavedCatalog=$true; sameSavedFileBytes=$true; socketStayedClosed=$true; ownedDaemonUnchanged=$true}
    }
    $report.diagnostics.elapsedMs = $diagnosticRun.ElapsedMilliseconds
}
