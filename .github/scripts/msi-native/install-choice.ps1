param(
    [Parameter(Mandatory)][string]$Composition,
    [Parameter(Mandatory)][string]$Evidence
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes
$automation = [System.Windows.Automation.AutomationElement]
$property = [System.Windows.Automation.PropertyCondition]
$root = $automation::RootElement
$scope = [System.Windows.Automation.TreeScope]
$deadline = [DateTime]::UtcNow.AddSeconds(25)
$dialog = $null
do {
    $dialog = $root.FindFirst($scope::Children, $property::new($automation::NameProperty, 'Sidravia Setup'))
    if (!$dialog) { Start-Sleep -Milliseconds 100 }
} while (!$dialog -and [DateTime]::UtcNow -lt $deadline)
if (!$dialog) { throw 'The Sidravia first-install dialog never appeared on the ordinary user desktop.' }
$ids = [System.Windows.Automation.ControlType]
$check = $dialog.FindFirst($scope::Descendants, $property::new($automation::ControlTypeProperty, $ids::CheckBox))
if (!$check -or $check.Current.Name -notmatch 'Install .*Core only') { throw 'Core-only checkbox missing' }
$toggle = $check.GetCurrentPattern([System.Windows.Automation.TogglePattern]::Pattern)
$default = $toggle.Current.ToggleState.ToString()
if ($default -cne 'Off') { throw 'First install does not default to the desktop and Core' }
if ($Composition -ceq 'core') { $toggle.Toggle() }
$selection = $toggle.Current.ToggleState.ToString()
$expected = @{core='On'; gui='Off'}[$Composition]
if ($selection -cne $expected) { throw 'First-install checkbox did not accept the user choice' }
$button = $dialog.FindFirst($scope::Descendants, $property::new($automation::NameProperty, 'Install'))
if (!$button -or $button.Current.ControlType -ne $ids::Button) { throw 'Install button missing' }
@{window=$dialog.Current.Name; checkbox=$check.Current.Name; default=$default; selected=$selection; action=$button.Current.Name} |
    ConvertTo-Json | Set-Content -LiteralPath $Evidence -Encoding UTF8
$button.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke()
