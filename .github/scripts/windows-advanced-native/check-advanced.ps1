param([ValidateSet('advanced','selection','diagnostics')][string]$Mode = 'advanced', [string]$Python)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'windows_native_ipc.ps1')
Add-Type -AssemblyName Accessibility, System.IO.Compression.FileSystem
# Flutter's stock Windows engine exposes its rendered semantics through OBJID_CLIENT.
Add-Type -ReferencedAssemblies ([Accessibility.IAccessible].Assembly.Location) -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using Accessibility;

public static class StockFlutterAccessibility {
    private const uint ClientObject = 0xFFFFFFFC;
    private const int Unavailable = 0x1;
    private const int Invisible = 0x8000;
    private const int Offscreen = 0x10000;
    private const int PushButton = 0x2b;

    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern IntPtr FindWindowEx(IntPtr parent, IntPtr after, string windowClass, string title);

    [DllImport("user32.dll")]
    private static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint pid);

    [DllImport("oleacc.dll")]
    private static extern int AccessibleObjectFromWindow(
        IntPtr hwnd, uint objectId, ref Guid interfaceId, [MarshalAs(UnmanagedType.Interface)] out IAccessible element);

    [DllImport("oleacc.dll")]
    private static extern int AccessibleChildren(
        IAccessible element, int start, int limit,
        [Out, MarshalAs(UnmanagedType.LPArray, ArraySubType = UnmanagedType.Struct)] object[] children,
        out int count);

    public sealed class Control {
        public string Name;
        public bool Enabled;
        internal IAccessible Element;
        internal int ChildId;
    }

    public static Control[] Read(IntPtr owner, uint expectedPid) {
        return ReadCore(owner, expectedPid, false, false);
    }

    public static Control[] ReadDiagnosticSnapshot(IntPtr owner, uint expectedPid) {
        return ReadCore(owner, expectedPid, true, false);
    }

    private static Control[] ReadCore(IntPtr owner, uint expectedPid, bool snapshotOnly, bool includeOffscreen) {
        IntPtr flutterView = FindWindowEx(owner, IntPtr.Zero, "FLUTTERVIEW", null);
        uint pid;
        if (flutterView == IntPtr.Zero || GetWindowThreadProcessId(flutterView, out pid) == 0 || pid != expectedPid) {
            return new Control[0];
        }
        Guid iid = typeof(IAccessible).GUID;
        IAccessible root;
        if (AccessibleObjectFromWindow(flutterView, ClientObject, ref iid, out root) < 0 || root == null) {
            return new Control[0];
        }
        var controls = new List<Control>();
        int remaining = 512;
        Walk(root, 0, controls, 0, ref remaining, snapshotOnly, includeOffscreen);
        return controls.ToArray();
    }

    public static bool InvokeNamed(IntPtr owner, uint expectedPid, string name, bool prefix) {
        return InvokeNamedCore(owner, expectedPid, name, prefix, false);
    }

    public static bool InvokeDiagnosticsRemove(IntPtr owner, uint expectedPid) {
        return InvokeNamedCore(owner, expectedPid, "移除当前会话", true, true);
    }

    private static bool InvokeNamedCore(IntPtr owner, uint expectedPid, string name, bool prefix,
                                       bool includeOffscreen) {
        Control match = null;
        foreach (Control control in ReadCore(owner, expectedPid, false, includeOffscreen)) {
            bool named = prefix ? control.Name.StartsWith(name, StringComparison.Ordinal)
                : String.Equals(control.Name, name, StringComparison.Ordinal);
            if (!control.Enabled || !named) continue;
            object role;
            try { role = control.Element.get_accRole(control.ChildId); }
            catch (COMException) { continue; }
            // Flutter exports a push-button role and maps the default action to
            // semantics tap. Its MSAA bridge does not supply a default verb.
            if (!(role is int) || (int)role != PushButton) continue;
            if (match != null) throw new InvalidOperationException("Ambiguous owner control: " + name);
            match = control;
        }
        if (match == null) return false;
        match.Element.accDoDefaultAction(match.ChildId);
        return true;
    }

    private static bool IsSnapshot(string value) {
        return !String.IsNullOrEmpty(value) && value.Contains("\"capturedAt\"") && value.Contains("\"sessions\"");
    }

    private static void Walk(IAccessible node, int childId, List<Control> controls, int depth, ref int remaining,
                             bool snapshotOnly, bool includeOffscreen) {
        if (depth >= 32 || remaining-- <= 0) return;
        try {
            string label = node.get_accName(childId);
            object value = node.get_accState(childId);
            int state = value is int ? (int)value : 0;
            if (snapshotOnly && !IsSnapshot(label) && Object.Equals(node.get_accRole(childId), 0x2a)) {
                label = node.get_accValue(childId);
            }
            if ((snapshotOnly ? IsSnapshot(label) : !String.IsNullOrEmpty(label)) &&
                    (state & (includeOffscreen ? Invisible : Invisible | Offscreen)) == 0) {
                controls.Add(new Control { Name = label, Enabled = (state & Unavailable) == 0, Element = node, ChildId = childId });
            }
        } catch (COMException) {
            // A frame may have rebuilt the node. Subsequent observations remain bounded.
        }
        if (childId != 0 || remaining <= 0) return;
        try {
            int limit = Math.Min(node.accChildCount, remaining);
            if (limit <= 0) return;
            object[] children = new object[limit];
            int count;
            if (AccessibleChildren(node, 0, limit, children, out count) < 0) return;
            for (int i = 0; i < count && remaining > 0; i++) {
                var element = children[i] as IAccessible;
                if (element != null) Walk(element, 0, controls, depth + 1, ref remaining, snapshotOnly, includeOffscreen);
                else if (children[i] is int) Walk(node, (int)children[i], controls, depth + 1, ref remaining, snapshotOnly, includeOffscreen);
            }
        } catch (COMException) {
            // Unavailable nodes will be refreshed on the next observation.
        }
    }
}
'@

$version = '0.7.0-alpha.1'
$build = 'c84f7b812d968dd7f9ec1eb0b6fbba1bf770b589'
$archiveName = 'sidravia-v0.7.0-alpha.1-windows-amd64-gui-portable.zip'
$archive = Join-Path $PSScriptRoot "fixtures/$archiveName"
$producer = Join-Path $PSScriptRoot 'fixtures/verification.json'
$pins = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'fixtures/pins.json') -Raw -Encoding UTF8 | ConvertFrom-Json
$archiveSha = $pins.archiveSha256
$producerSha = $pins.producerSha256
$bundle = Join-Path $PSScriptRoot 'stock-portable'
$session = (Get-Process -Id $PID).SessionId
$report = @{status='failed'; buildId=$build; version=$version; architecture=$env:PROCESSOR_ARCHITECTURE;
    phase='exact-portable-input'; session=$session}
$daemon = $null
$gui = $null
$canStop = $false
$state = $null

function LocalSha([string]$Path) {
    $digest = [Security.Cryptography.SHA256]::Create()
    try {
        $source = [IO.File]::Open($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::ReadWrite)
        try {
            [BitConverter]::ToString($digest.ComputeHash($source)).Replace('-', '').ToLowerInvariant()
        } finally { $source.Dispose() }
    } finally { $digest.Dispose() }
}

function Wait-Observed([scriptblock]$Condition, [string]$Reason, [int]$Seconds = 18) {
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    do {
        if (& $Condition) { return }
        Start-Sleep -Milliseconds 125
    } while ([DateTime]::UtcNow -lt $deadline)
    throw $Reason
}

function Read-DaemonTrace {
    foreach ($file in (Get-ChildItem -LiteralPath (Join-Path $state 'logs') -Filter 'sidraviad-*.log' -File | Sort-Object Name)) {
        foreach ($line in (Get-Content -LiteralPath $file.FullName -Encoding UTF8)) {
            if ($line -match '\bevent=(ipc_request_completed|ipc_request_rejected|ipc_response_failed)\b') {
                $type = $Matches[1]
                $method = if ($line -match '\bmethod=([a-zA-Z0-9_.-]+)\b') { $Matches[1] } else { 'unknown' }
                "$type/$method"
            }
        }
    }
}

function Own-ConfigurationSnapshot {
    @(
        Get-ChildItem -LiteralPath $state -Filter 'configurations*.json' -File |
            Sort-Object Name |
            ForEach-Object { "$($_.Name) $(LocalSha $_.FullName)" }
    ) -join "`n"
}

function Assert-AdvancedDaemon($Info, $ExpectedProcess) {
    $status = Invoke-NativeAcceptanceIpc $Info 'daemon.status'
    if ($status.mode -cne 'headless' -or $status.sessionMode -cne 'multi' -or
        $status.pid -ne $ExpectedProcess.Id -or $status.productVersion -cne $version -or
        $status.buildId -cne $build -or $status.desktopOwnerPid -or $status.desktopOwnerStart) {
        throw 'advanced_daemon_identity_or_ownership_changed'
    }
    $sessions = Invoke-NativeAcceptanceIpc $Info 'session.list'
    if (@($sessions.sessions | Where-Object { $null -ne $_ }).Count -ne 0) {
        throw 'advanced_daemon_has_a_session'
    }
}

function Assert-OwnedGeneration($ExpectedProcess, [long]$Birth, [string]$RuntimeSha, [int]$GuiOwnerPid = 0) {
    $running = @(Get-CimInstance Win32_Process -Filter "Name = 'sidraviad.exe'" |
        Where-Object { $_.ExecutablePath -ieq $daemonPath -and $_.SessionId -eq $session })
    $helpers = @($running | Where-Object {
        $GuiOwnerPid -gt 0 -and $_.ParentProcessId -eq $GuiOwnerPid -and
        $_.CommandLine -match '\sgui\s+bootstrap(?:\s|$)' -and
        $_.CommandLine -match "(?:^|\s)--owner-pid\s+$GuiOwnerPid(?:\s|$)"
    })
    $actual = @($running | Where-Object { $helpers.ProcessId -notcontains $_.ProcessId })
    if ($actual.Count -ne 1 -or $actual[0].ProcessId -ne $ExpectedProcess.Id) {
        throw "advanced_only_daemon_pid_unexpected: $($actual.ProcessId -join ',')"
    }
    if ($ExpectedProcess.HasExited -or $ExpectedProcess.StartTime.ToFileTimeUtc() -ne $Birth) {
        throw 'advanced_daemon_generation_changed'
    }
    if ((LocalSha $runtime) -cne $RuntimeSha) { throw 'advanced_daemon_runtime_record_changed' }
}

function Read-OwnedControls($Process) {
    $Process.Refresh()
    if ($Process.MainWindowHandle -eq [IntPtr]::Zero) { return }
    [StockFlutterAccessibility]::Read($Process.MainWindowHandle, [uint32]$Process.Id)
}

try {
    if ($archiveSha -cnotmatch '^[0-9a-f]{64}$' -or $producerSha -cnotmatch '^[0-9a-f]{64}$' -or
        (LocalSha $archive) -cne $archiveSha -or (LocalSha $producer) -cne $producerSha) {
        throw 'stock_amd64_portable_archive_or_producer_hash_mismatch'
    }
    $proof = Get-Content -LiteralPath $producer -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($proof.buildId -cne $build -or $proof.version -cne $version -or $proof.target -cne 'windows-amd64' -or
        $proof.payloadKind -cne 'gui' -or $proof.artifactHashes.$archiveName -cne $archiveSha) {
        throw 'stock_amd64_producer_identity_mismatch'
    }
    [IO.Compression.ZipFile]::ExtractToDirectory($archive, $bundle)
    if ([IO.File]::ReadAllText((Join-Path $bundle 'sidravia.layout')) -cne "sidravia-layout-v1 portable gui`n") {
        throw 'stock_amd64_portable_layout_mismatch'
    }
    $manifestPath = Join-Path $bundle 'sidravia-files.json'
    if ((LocalSha $manifestPath) -cne $proof.productOwnershipSha256) {
        throw 'stock_amd64_portable_ownership_sha256_mismatch'
    }
    $manifest = Get-Content -LiteralPath $manifestPath -Raw -Encoding UTF8 | ConvertFrom-Json
    $report.input = @{archive=$archiveName; sha256=$archiveSha; producerSha256=$producerSha;
        sourceRun=$pins.sourceRun; sourceArtifactId=$pins.artifactId; sourceArtifactDigest=$pins.artifactDigest}
    foreach ($name in 'Sidravia.exe','sidraviad.exe','sidraviactl.exe') {
        $path = Join-Path $bundle $name
        $owned = @($manifest.files | Where-Object { $_.path -ceq $name })
        if ($owned.Count -ne 1 -or (LocalSha $path) -cne $owned[0].sha256) {
            throw 'stock_amd64_executable_sha256_mismatch'
        }
        $image = [IO.File]::ReadAllBytes($path)
        if ([BitConverter]::ToUInt16($image, [BitConverter]::ToInt32($image, 0x3c) + 4) -ne 0x8664) {
            throw 'stock_portable_executable_is_not_native_amd64'
        }
    }
    $daemonPath = Join-Path $bundle 'sidraviad.exe'
    $ctl = Join-Path $bundle 'sidraviactl.exe'
    $app = Join-Path $bundle 'Sidravia.exe'
    $env:SIDRAVIA_NAMESPACE = "stock-$Mode-gui-proof"
    $state = Join-Path $bundle ('namespaces/' + $env:SIDRAVIA_NAMESPACE)
    $runtime = Join-Path $state 'runtime.json'
    $null = New-Item -ItemType Directory -Path (Join-Path $state 'institution-profiles') -Force
    Copy-Item -Path (Join-Path $bundle 'institution-profiles/*.json') -Destination (Join-Path $state 'institution-profiles')
    '{"schemaVersion":3,"appearanceMode":"system","diagnosticsExpanded":false,"closeBehavior":"exit","startHidden":false}' |
        Set-Content -LiteralPath (Join-Path $state 'gui-settings.json') -Encoding ASCII

    if ($Mode -in 'selection','diagnostics') {
        . (Join-Path $PSScriptRoot 'check-selection.ps1')
        return
    }

    $report.phase = 'owned-headless-multi-before-gui'
    & $ctl daemon start --multi-session --log-level debug | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'stock_ctl_advanced_start_failed' }
    $canStop = $true
    Wait-Observed { Test-Path -LiteralPath $runtime } 'stock_advanced_runtime_not_ready'
    $info = Get-Content -LiteralPath $runtime -Raw -Encoding UTF8 | ConvertFrom-Json
    $daemon = Get-Process -Id $info.pid
    $birth = $daemon.StartTime.ToFileTimeUtc()
    $runtimeSha = LocalSha $runtime
    Assert-OwnedGeneration $daemon $birth $runtimeSha
    Assert-AdvancedDaemon $info $daemon
    $catalogBefore = Own-ConfigurationSnapshot
    $null = Invoke-NativeAcceptanceIpc $info 'configuration.list'
    Wait-Observed { (Read-DaemonTrace) -contains 'ipc_request_completed/configuration.list' } 'debug_trace_observer_missing'
    $before = @(Read-DaemonTrace)

    $report.phase = 'stock-gui-discovers-and-refuses-multi'
    $gui = Start-Process -FilePath $app -ArgumentList @('--skip-auto-login','--start-visible') -PassThru
    if ($gui.Path -ine $app -or $gui.SessionId -ne $session) { throw 'stock_gui_process_identity_mismatch' }
    $wanted = '多会话模式正在运行，请使用命令行（sidraviactl）管理'
    # Retry and configuration navigation are read-only when no GUI session can attach.
    $blocked = @('开始连接','断开连接','添加配置','选择配置','停止会话')
    $deadline = [DateTime]::UtcNow.AddSeconds(21)
    do {
        if ($gui.HasExited) { throw 'stock_gui_exited_before_restriction' }
        Assert-OwnedGeneration $daemon $birth $runtimeSha $gui.Id
        $controls = @(Read-OwnedControls $gui)
        $visible = @($controls | Where-Object { ($_.name -replace '\s+','') -clike "*$($wanted -replace '\s+','')*" })
        if ($visible.Count) { break }
        Start-Sleep -Milliseconds 150
    } while ([DateTime]::UtcNow -lt $deadline)
    $report.ui = @{transport='Windows MSAA IAccessible'; guiPid=$gui.Id; visibleNodeCount=$controls.Count;
        observedNames=@($controls | Select-Object -First 35 -ExpandProperty name)}
    if (!$visible.Count) { throw 'stock_gui_advanced_restriction_not_present_in_accessibility_tree' }
    if (@($controls | Where-Object { $_.enabled -and $blocked -ccontains $_.name }).Count) {
        throw 'stock_gui_exposes_enabled_unavailable_action'
    }
    $report.ui.notice = $wanted
    $report.ui.restrictedControlsUnavailable = $true

    $report.phase = 'stock-gui-close-preserves-external-daemon'
    if (!$gui.CloseMainWindow() -or !$gui.WaitForExit(12000) -or $gui.ExitCode -ne 0) {
        throw 'stock_gui_normal_close_failed'
    }
    Wait-Observed {
        @(Read-DaemonTrace | Select-Object -Skip $before.Count) -contains 'ipc_request_completed/daemon.status'
    } 'advanced_discovery_did_not_contact_the_real_daemon'
    $observed = @(Read-DaemonTrace | Select-Object -Skip $before.Count)
    $report.ui.ipcDuringGui = $observed
    if (@($observed | Where-Object { $_ -cne 'ipc_request_completed/daemon.status' }).Count) {
        throw 'stock_gui_queried_or_attempted_to_write_business_state'
    }
    Assert-OwnedGeneration $daemon $birth $runtimeSha
    Assert-AdvancedDaemon $info $daemon
    if ((Own-ConfigurationSnapshot) -cne $catalogBefore) { throw 'stock_gui_changed_saved_configurations' }
    $report.externalDaemon = @{pid=$daemon.Id; sameGeneration=$true; remainedHeadless=$true;
        sessionMode='multi'; zeroSessions=$true; noDesktopOwner=$true; preservedAfterNormalClose=$true}
    $report.status = 'passed'
} catch {
    $report.reason = $_.Exception.Message
    throw
} finally {
    try {
        if ($gui -and !$gui.HasExited) { $gui.Kill(); $null = $gui.WaitForExit(6000) }
        if ($canStop) {
            & $ctl daemon stop | Out-Null
            if ($LASTEXITCODE -ne 0 -or ($daemon -and !$daemon.WaitForExit(12000)) -or
                (Test-Path -LiteralPath $runtime)) { throw 'stock_advanced_fixture_cleanup_failed' }
            $report.runtimeCleanup = 'passed'
        }
        if ($state -and (Test-Path -LiteralPath $state)) {
            Remove-Item -LiteralPath $state -Recurse -Force
            if (Test-Path -LiteralPath $state) { throw 'stock_advanced_owned_namespace_cleanup_failed' }
            $report.portableNamespaceCleanup = 'passed'
        }
    } catch {
        $report.status = 'failed'
        $report.cleanupError = $_.Exception.Message
        throw
    } finally {
        $report | ConvertTo-Json -Depth 8 |
            Set-Content -LiteralPath (Join-Path $PSScriptRoot 'result/receipt.json') -Encoding UTF8
    }
}
