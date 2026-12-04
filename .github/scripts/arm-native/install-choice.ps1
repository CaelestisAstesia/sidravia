param(
    [Parameter(Mandatory)][string]$Composition,
    [Parameter(Mandatory)][string]$Evidence
)
$ErrorActionPreference = 'Stop'
Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Text;

public static class SidraviaSetupControls {
    private delegate bool FindWindow(IntPtr window, IntPtr parameter);
    [DllImport("user32.dll")] private static extern bool EnumWindows(FindWindow callback, IntPtr parameter);
    [DllImport("user32.dll")] private static extern bool EnumChildWindows(IntPtr window, FindWindow callback, IntPtr parameter);
    [DllImport("user32.dll")] private static extern bool IsWindowVisible(IntPtr window);
    [DllImport("user32.dll")] private static extern uint GetWindowThreadProcessId(IntPtr window, out uint process);
    [DllImport("user32.dll", CharSet=CharSet.Unicode)] private static extern IntPtr SendMessage(IntPtr window, uint message, IntPtr wParam, StringBuilder text);
    [DllImport("user32.dll")] private static extern IntPtr SendMessage(IntPtr window, uint message, IntPtr wParam, IntPtr lParam);
    [DllImport("user32.dll")] private static extern bool PostMessage(IntPtr window, uint message, IntPtr wParam, IntPtr lParam);

    public static string Text(IntPtr window) {
        var text = new StringBuilder(256);
        SendMessage(window, 13, (IntPtr)text.Capacity, text); // WM_GETTEXT
        return text.ToString();
    }

    public static IntPtr[] Find() {
        var controls = new List<IntPtr>();
        EnumWindows((window, unused) => {
            if (!IsWindowVisible(window) || Text(window) != "Sidravia Setup") { return true; }
            uint id;
            GetWindowThreadProcessId(window, out id);
            try {
                using (var process = Process.GetProcessById((int)id)) {
                    if (process.ProcessName != "msiexec" || process.SessionId != Process.GetCurrentProcess().SessionId) { return true; }
                }
            } catch (ArgumentException) { return true; }
            EnumChildWindows(window, (child, unusedChild) => {
                var text = Text(child).Replace("&", "");
                if (text == "Install Core only") { controls.Insert(0, child); }
                if (text == "Install") { controls.Add(child); }
                return true;
            }, IntPtr.Zero);
            return controls.Count != 2;
        }, IntPtr.Zero);
        return controls.ToArray();
    }

    public static int Checked(IntPtr window) {
        return SendMessage(window, 0x00F0, IntPtr.Zero, IntPtr.Zero).ToInt32(); // BM_GETCHECK
    }

    public static void Press(IntPtr window) {
        if (!PostMessage(window, 0x00F5, IntPtr.Zero, IntPtr.Zero)) { throw new InvalidOperationException("could not click installer control"); } // BM_CLICK
    }
}
'@
$deadline = [DateTime]::UtcNow.AddSeconds(25)
do {
    $controls = [SidraviaSetupControls]::Find()
    if ($controls.Count -ne 2) { Start-Sleep -Milliseconds 100 }
} while ($controls.Count -ne 2 -and [DateTime]::UtcNow -lt $deadline)
if ($controls.Count -ne 2) { throw 'The Sidravia first-install controls did not appear in the ordinary user session.' }
$default = [SidraviaSetupControls]::Checked($controls[0])
if ($default -ne 0) { throw 'First install does not default to the desktop and Core' }
$expected = if ($Composition -ceq 'core') { 1 } else { 0 }
if ($expected) { [SidraviaSetupControls]::Press($controls[0]) }
$deadline = [DateTime]::UtcNow.AddSeconds(2)
do {
    $selected = [SidraviaSetupControls]::Checked($controls[0])
    if ($selected -ne $expected) { Start-Sleep -Milliseconds 50 }
} while ($selected -ne $expected -and [DateTime]::UtcNow -lt $deadline)
if ($selected -ne $expected) { throw 'First-install checkbox did not accept the user choice' }
@{window='Sidravia Setup'; checkbox=[SidraviaSetupControls]::Text($controls[0]); default=$default;
  selected=$selected; action=[SidraviaSetupControls]::Text($controls[1]); automation='Win32 actual dialog controls'} |
    ConvertTo-Json | Set-Content -LiteralPath $Evidence -Encoding UTF8
[SidraviaSetupControls]::Press($controls[1])
