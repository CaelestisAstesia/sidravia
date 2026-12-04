param([Parameter(Mandatory)][string]$Output)
$ErrorActionPreference = 'Stop'
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;

public static class TrayPreflight {
    [DllImport("kernel32.dll")]
    private static extern uint GetCurrentThreadId();
    [DllImport("user32.dll")]
    private static extern IntPtr GetProcessWindowStation();
    [DllImport("user32.dll")]
    private static extern IntPtr GetThreadDesktop(uint id);
    [DllImport("user32.dll")]
    private static extern IntPtr OpenInputDesktop(uint flags, bool inherit, uint access);
    [DllImport("user32.dll")]
    private static extern bool CloseDesktop(IntPtr handle);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern bool GetUserObjectInformation(IntPtr handle, int index, StringBuilder name, int size, out int required);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    public static extern IntPtr FindWindow(string className, string title);
    [DllImport("user32.dll")]
    private static extern uint GetWindowThreadProcessId(IntPtr window, out uint pid);

    [DllImport("kernel32.dll")] private static extern IntPtr OpenProcess(uint access, bool inherit, uint pid);
    [DllImport("kernel32.dll")] private static extern bool CloseHandle(IntPtr handle);
    [DllImport("advapi32.dll")] private static extern bool OpenProcessToken(IntPtr process, uint access, out IntPtr token);
    [DllImport("advapi32.dll")] private static extern bool GetTokenInformation(IntPtr token, int type, IntPtr info, int size, out int needed);
    [DllImport("advapi32.dll")] private static extern IntPtr GetSidSubAuthorityCount(IntPtr sid);
    [DllImport("advapi32.dll")] private static extern IntPtr GetSidSubAuthority(IntPtr sid, uint index);

    public static int Integrity(uint pid) {
        IntPtr process = OpenProcess(0x1000, false, pid);
        if (process == IntPtr.Zero) return 0;
        try {
            IntPtr token;
            if (!OpenProcessToken(process, 8, out token)) return 0;
            try {
                int size;
                GetTokenInformation(token, 25, IntPtr.Zero, 0, out size);
                if (size <= IntPtr.Size) return 0;
                IntPtr data = Marshal.AllocHGlobal(size);
                try {
                    if (!GetTokenInformation(token, 25, data, size, out size)) return 0;
                    IntPtr sid = Marshal.ReadIntPtr(data);
                    byte count = Marshal.ReadByte(GetSidSubAuthorityCount(sid));
                    return count == 0 ? 0 : Marshal.ReadInt32(GetSidSubAuthority(sid, (uint)count - 1));
                } finally { Marshal.FreeHGlobal(data); }
            } finally { CloseHandle(token); }
        } finally { CloseHandle(process); }
    }

    private static string Name(IntPtr handle) {
        if (handle == IntPtr.Zero) return null;
        var name = new StringBuilder(256);
        int required;
        return GetUserObjectInformation(handle, 2, name, name.Capacity * 2, out required) ? name.ToString() : null;
    }
    public static string Station() { return Name(GetProcessWindowStation()); }
    public static string Desktop() { return Name(GetThreadDesktop(GetCurrentThreadId())); }
    public static string InputDesktop() {
        IntPtr input = OpenInputDesktop(0, false, 1);
        if (input == IntPtr.Zero) return null;
        try { return Name(input); } finally { CloseDesktop(input); }
    }
    public static uint WindowPid(IntPtr window) {
        uint pid;
        return GetWindowThreadProcessId(window, out pid) != 0 ? pid : 0U;
    }
}
'@

$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$principal = [Security.Principal.WindowsPrincipal]::new($identity)
$session = (Get-Process -Id $PID).SessionId
$taskbar = [TrayPreflight]::FindWindow('Shell_TrayWnd', $null)
$report = @{
    session=$session; integrityRid=[TrayPreflight]::Integrity($PID); administrator=$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    station=[TrayPreflight]::Station(); desktop=[TrayPreflight]::Desktop(); inputDesktop=[TrayPreflight]::InputDesktop()
    taskbarWindow=($taskbar -ne [IntPtr]::Zero); sameAccountExplorer=$false; sameSessionExplorer=$false
    topology='no_taskbar'; inputSent=$false
}
try {
    if ($report.taskbarWindow) {
        $shellPid = [TrayPreflight]::WindowPid($taskbar)
        $shell = Get-CimInstance Win32_Process -Filter "ProcessId = $shellPid"
        if (!$shell -or $shell.Name -ine 'explorer.exe') {
            $report.topology = 'taskbar_owner_is_not_verified_explorer'
            return
        }
        $owner = Invoke-CimMethod -InputObject $shell -MethodName GetOwnerSid
        $report.sameSessionExplorer = $shell.SessionId -eq $session
        $report.sameAccountExplorer = $owner.ReturnValue -eq 0 -and $owner.Sid -ceq $identity.User.Value
        if (!$report.sameSessionExplorer -or !$report.sameAccountExplorer) {
            $report.topology = 'foreign_taskbar_owner'
            return
        }
        if ($session -eq 0 -or $report.station -cne 'WinSta0' -or !$report.desktop -or
            $report.desktop -cne $report.inputDesktop) {
            $report.topology = 'own_explorer_without_verified_input_desktop'
            return
        }
        $report.topology = 'owned_interactive_explorer'
        $report.explorerIntegrityRid = [TrayPreflight]::Integrity($shellPid)
        Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
        $element = [Windows.Automation.AutomationElement]::FromHandle($taskbar)
        $report.taskbarAccessible = $null -ne $element -and $element.Current.ProcessId -eq $shellPid
        if ($report.taskbarAccessible) {
            # Read only this Explorer taskbar, never the desktop-wide accessibility tree.
            $nodes = $element.FindAll('Descendants', [Windows.Automation.Condition]::TrueCondition)
            $report.taskbarAutomationIds = @($nodes | Select-Object -First 100 | ForEach-Object {
                $_.Current.AutomationId
            } | Where-Object { $_ } | Select-Object -Unique)
        }
    }
} finally {
    $report | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath $Output -Encoding UTF8
}
