# Dot-sourced by the stock ZIP verifier on the dedicated hosted Explorer desktop.
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;

public static class StockNativeMenu {
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr window);
    [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr window);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr window, out uint pid);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern IntPtr FindWindowEx(IntPtr parent, IntPtr after, string className, string title);
    [DllImport("user32.dll")] private static extern bool GetGUIThreadInfo(uint thread, ref Info info);

    [StructLayout(LayoutKind.Sequential)]
    private struct Info {
        public int Size; public int Flags;
        public IntPtr Active, Focus, Capture, MenuOwner, MoveSize, Caret;
        public int Left, Top, Right, Bottom;
    }

    public static IntPtr OwnedPopup(IntPtr owner, uint pid, out string evidence) {
        uint actual;
        uint thread = GetWindowThreadProcessId(owner, out actual);
        if (thread == 0 || actual != pid) {
            evidence = "gui_owner_unavailable";
            return IntPtr.Zero;
        }
        Info state = new Info();
        state.Size = Marshal.SizeOf(typeof(Info));
        bool stateKnown = GetGUIThreadInfo(thread, ref state);
        int own = 0, other = 0;
        IntPtr exact = IntPtr.Zero;
        for (IntPtr menu = FindWindowEx(IntPtr.Zero, IntPtr.Zero, "#32768", null);
             menu != IntPtr.Zero; menu = FindWindowEx(IntPtr.Zero, menu, "#32768", null)) {
            if (!IsWindowVisible(menu)) continue;
            if (GetWindowThreadProcessId(menu, out actual) == thread && actual == pid) {
                own++;
                if (stateKnown && state.MenuOwner == owner && (state.Flags & 0x14) != 0) exact = menu;
            } else {
                other++;
            }
        }
        evidence = String.Format("threadState={0} flags=0x{1:x} menuOwnerMatches={2} ownPopups={3} otherPopups={4}",
                                 stateKnown, state.Flags, state.MenuOwner == owner, own, other);
        return own == 1 ? exact : IntPtr.Zero;
    }
}
'@

function Invoke-StockTrayItem([string]$Item, [string]$EvidenceName) {
    $trace = Join-Path $PSScriptRoot "result/$EvidenceName.log"
    $request = Start-Process -FilePath (Join-Path $PSScriptRoot 'tray-menu.exe') -PassThru -WindowStyle Hidden -ArgumentList @($mainWindow.ToInt64(),$gui.Id,$taskbarPid) -RedirectStandardOutput $trace
    try {
        # Hold a handle before the short-lived client exits; its accepted result
        # does not establish that Explorer actually opened our application menu.
        $null = $request.Handle
        $observation = @{ hwnd=[IntPtr]::Zero; states=@(); clientExit=$null }
        try {
            Wait-Observed {
                $diagnostic = ''
                $observation.hwnd = [StockNativeMenu]::OwnedPopup($mainWindow, [uint32]$gui.Id, [ref]$diagnostic)
                if ($observation.states -cnotcontains $diagnostic) { $observation.states += $diagnostic }
                if ($observation.hwnd -ne [IntPtr]::Zero) { return $true }
                if ($request.WaitForExit(0)) {
                    $observation.clientExit = $request.ExitCode
                    $accepted = (Get-Content -LiteralPath $trace) -ccontains 'explorer_show_context_menu_accepted'
                    if ($null -ne $observation.clientExit -and $observation.clientExit -ne 0 -and !$accepted) {
                        throw ("stock_tray_context_request_failed exit=" + $observation.clientExit + ": " + ((Get-Content -LiteralPath $trace) -join ' / '))
                    }
                }
                return $false
            } 'stock_gui_owned_native_popup_not_observed' 8
        } finally {
            $report.tray["${EvidenceName}MenuObservation"] = @{clientExit=$observation.clientExit; windowStates=$observation.states}
        }
        $popup = [Windows.Automation.AutomationElement]::FromHandle($observation.hwnd)
        if (!$popup -or $popup.Current.ProcessId -ne $gui.Id) { throw 'stock_tray_popup_uia_owner_changed' }
        $items = $popup.FindAll([Windows.Automation.TreeScope]::Descendants, [Windows.Automation.Condition]::TrueCondition)
        $nodes = @($items | Where-Object { $_.Current.ControlType -eq [Windows.Automation.ControlType]::MenuItem })
        $matching = @($nodes | Where-Object { $_.Current.Name -ceq $Item -and $_.Current.IsEnabled })
        $entry = @{menuOwnerPid=$gui.Id; nativeMenuHwnd=$observation.hwnd.ToInt64(); selected=$Item;
            visibleMenuItems=@($nodes | ForEach-Object { $_.Current.Name })}
        $report.tray[$EvidenceName] = $entry
        if ($matching.Count -ne 1) { throw "stock_tray_native_menu_item_not_unique: $Item" }
        $action = $matching[0].GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern)
        $action.Invoke()
        if (!$request.WaitForExit(6000) -or $request.ExitCode -ne 0) { throw 'stock_tray_uia_request_did_not_complete' }
        $entry.invoked = $true
    } finally {
        if (!$request.HasExited) {
            $request.Kill()
            $null = $request.WaitForExit(4000)
        }
        $request.Dispose()
    }
}

$report.phase = 'same-account-high-owned-explorer'
$contextFile = Join-Path $PSScriptRoot 'result/explorer-context.json'
& (Join-Path $PSScriptRoot 'tray-preflight.ps1') -Output $contextFile
$context = Get-Content -LiteralPath $contextFile -Raw -Encoding UTF8 | ConvertFrom-Json
if ($context.topology -cne 'owned_interactive_explorer' -or !$context.administrator -or
    $context.integrityRid -ne 12288 -or $context.explorerIntegrityRid -ne 12288 -or !$context.taskbarAccessible) {
    throw 'stock_tray_needs_same_account_high_explorer'
}
$report.scope = 'dedicated_hosted_runner_same_account_high_explorer_interop'
$report.integrityRid = $context.integrityRid
$report.explorerIntegrityRid = $context.explorerIntegrityRid
$report.independentOrdinaryAccount = $false
$taskbarPid = [TrayPreflight]::WindowPid([TrayPreflight]::FindWindow('Shell_TrayWnd', $null))
$report.tray = @{shellPid=$taskbarPid; noKeyboardOrPointerInput=$true}
$report.phase = 'stock-ordinary-gui-and-daemon-visible'
$gui = Start-Process -FilePath $app -ArgumentList @('--skip-auto-login','--start-visible') -PassThru
if ($gui.Path -ine $app -or $gui.SessionId -ne $session) { throw 'stock_tray_gui_process_identity_mismatch' }
Wait-Observed {
    if ($gui.HasExited) { throw 'stock_tray_gui_exited_early' }
    $gui.Refresh()
    $gui.MainWindowHandle -ne [IntPtr]::Zero -and (Test-Path -LiteralPath $runtime) -and
        [StockNativeMenu]::IsWindowVisible($gui.MainWindowHandle) -and
        @(Read-OwnedControls $gui | Where-Object { $_.Name -ceq '尚未配置' }).Count -gt 0
} 'stock_tray_gui_never_ready'
$mainWindow = $gui.MainWindowHandle
$info = Get-Content -LiteralPath $runtime -Raw -Encoding UTF8 | ConvertFrom-Json
$daemon = Get-Process -Id $info.pid
$canStop = $true
$birth = $daemon.StartTime.ToFileTimeUtc()
$runtimeSha = LocalSha $runtime
$status = Invoke-NativeAcceptanceIpc $info 'daemon.status'
if ($status.mode -cne 'desktop' -or $status.pid -ne $daemon.Id -or $status.desktopOwnerPid -ne $gui.Id -or
    $status.productVersion -cne $version -or $status.buildId -cne $build) { throw 'stock_tray_wrong_daemon_identity' }
Assert-OwnedGeneration $daemon $birth $runtimeSha $gui.Id
$report.tray.guiPid = $gui.Id
$report.tray.daemonPid = $daemon.Id
$report.tray.mainHwnd = $mainWindow.ToInt64()

$report.phase = 'normal-close-hides-window-with-same-daemon'
if (!$gui.CloseMainWindow()) { throw 'stock_tray_main_close_rejected' }
Wait-Observed {
    if ($gui.HasExited) { throw 'stock_tray_main_close_exited_instead_of_hiding' }
    ![StockNativeMenu]::IsWindowVisible($mainWindow)
} 'stock_tray_main_window_did_not_hide'
Assert-OwnedGeneration $daemon $birth $runtimeSha $gui.Id
$report.tray.hidden = $true

$report.phase = 'real-explorer-menu-restores-same-window'
Invoke-StockTrayItem '打开主界面' 'restore'
Wait-Observed { [StockNativeMenu]::IsWindowVisible($mainWindow) -and ![StockNativeMenu]::IsIconic($mainWindow) } 'stock_tray_main_window_not_restored'
Assert-OwnedGeneration $daemon $birth $runtimeSha $gui.Id
$report.tray.sameWindowRestored = $true
$report.tray.sameDaemonAfterRestore = $true

$report.phase = 'real-explorer-menu-exits-application'
$gui.Refresh()
if (!$gui.CloseMainWindow()) { throw 'stock_tray_second_close_rejected' }
Wait-Observed {
    if ($gui.HasExited) { throw 'stock_tray_second_close_exited_instead_of_hiding' }
    ![StockNativeMenu]::IsWindowVisible($mainWindow)
} 'stock_tray_second_close_did_not_hide'
Invoke-StockTrayItem '退出' 'exit'
if (!$gui.WaitForExit(12000) -or $gui.ExitCode -ne 0 -or !$daemon.WaitForExit(12000)) {
    throw 'stock_tray_exit_did_not_reap_gui_and_owned_daemon'
}
Wait-Observed { !(Test-Path -LiteralPath $runtime) } 'stock_tray_exit_left_runtime'
$canStop = $false
$report.tray.guiExited = $true
$report.tray.ownedDaemonExited = $true
$report.runtimeCleanup = 'passed'
$report.status = 'passed'
