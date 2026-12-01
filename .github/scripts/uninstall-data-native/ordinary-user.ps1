$ErrorActionPreference = 'Stop'
Start-Transcript -LiteralPath (Join-Path $PSScriptRoot 'ordinary-user.log')
try {
    Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
    Add-Type -AssemblyName System.Windows.Forms
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = [Security.Principal.WindowsPrincipal]::new($identity)
    if ($principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator) -or
        (Get-Process -Id $PID).SessionId -eq 0) {
        throw 'MSI fixture is not in an ordinary interactive session'
    }
    $window = [Windows.Forms.Form]::new()
    try { $null = $window.Handle } finally { $window.Dispose() }

    $msi = Join-Path $PSScriptRoot 'candidate.msi'
    $profileKey = "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList\$($identity.User.Value)"
    $homePath = [Environment]::ExpandEnvironmentVariables((Get-ItemProperty -LiteralPath $profileKey).ProfileImagePath)
    if (!$homePath) { throw 'The ordinary-user profile did not load' }
    $local = Join-Path $homePath 'AppData\Local'
    $roaming = Join-Path $homePath 'AppData\Roaming'
    $env:USERPROFILE = $homePath
    $env:APPDATA = $roaming
    $env:LOCALAPPDATA = $local
    $env:TEMP = Join-Path $local 'Temp'
    $env:TMP = $env:TEMP
    foreach ($path in $roaming,$env:TEMP) {
        $null = New-Item -ItemType Directory -Path $path -Force
    }
    $configRoot = Join-Path $roaming 'Sidravia'
    $config = Join-Path $configRoot 'configurations-v5.json'
    $settings = Join-Path $configRoot 'gui-settings.json'
    $logs = Join-Path $local 'Sidravia\logs'
    $productLog = Join-Path $logs 'manager.log'
    $external = Join-Path $logs 'user-export.txt'
    $installed = Join-Path $local 'Programs\Sidravia'
    $ctl = Join-Path $installed 'sidraviactl.exe'
    $desktop = Join-Path $installed 'Sidravia.exe'
    $manager = Join-Path $installed 'sidraviamanager.exe'
    $savedManager = Join-Path $local 'fixture-manager.exe'
    $engine = Join-Path $env:SystemRoot 'System32\msiexec.exe'
    $msiArguments = '"' + $msi + '"'

    function RunInstaller([string[]]$Arguments, [string]$Log) {
        $trace = '"' + (Join-Path $PSScriptRoot $Log) + '"'
        $process = Start-Process $engine -ArgumentList ($Arguments + @('/L*v', $trace)) -PassThru -Wait
        if ($process.ExitCode -ne 0) { throw "MSI $Log returned $($process.ExitCode)" }
    }

    function FindWindow([string]$Title, [int]$Seconds = 20) {
        $end = [DateTime]::UtcNow.AddSeconds($Seconds)
        $match = [Windows.Automation.PropertyCondition]::new(
            [Windows.Automation.AutomationElement]::NameProperty, $Title)
        do {
            $element = [Windows.Automation.AutomationElement]::RootElement.FindFirst(
                [Windows.Automation.TreeScope]::Children, $match)
            if ($element) { return $element }
            Start-Sleep -Milliseconds 150
        } until ([DateTime]::UtcNow -ge $end)
        throw "Native MSI did not show '$Title'"
    }

    function FindControl($Window, $Type, [string]$Name) {
        $controls = $Window.FindAll([Windows.Automation.TreeScope]::Descendants,
            [Windows.Automation.PropertyCondition]::new(
                [Windows.Automation.AutomationElement]::ControlTypeProperty, $Type))
        foreach ($control in $controls) {
            if (!$Name -or $control.Current.Name -eq $Name) { return $control }
        }
        throw "Native MSI did not expose the requested control: $Name"
    }

    function ClickButton($Window, [string]$Name) {
        $button = FindControl $Window ([Windows.Automation.ControlType]::Button) $Name
        $button.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
    }

    function InstallCore([string]$Log) {
        RunInstaller @('/i', $msiArguments, '/qn', 'SIDRAVIACOREONLY=1') $Log
        if (!(Test-Path -LiteralPath $ctl) -or (Test-Path -LiteralPath $desktop)) {
            throw 'Core MSI installed the wrong feature set'
        }
    }

    function InstallDesktop([string]$Log) {
        RunInstaller @('/i', $msiArguments, '/qn') $Log
        if (!(Test-Path -LiteralPath $ctl) -or !(Test-Path -LiteralPath $desktop)) {
            throw 'Desktop MSI did not install both required features'
        }
    }

    function ReceiptFingerprint([string]$File) {
        $sha = [System.Security.Cryptography.SHA256]::Create()
        try {
            return [Convert]::ToBase64String($sha.ComputeHash([IO.File]::ReadAllBytes($File)))
        } finally {
            $sha.Dispose()
        }
    }

    function CredentialExists([string]$Reference) {
        $entries = & "$env:SystemRoot\System32\cmdkey.exe" /list
        if ($LASTEXITCODE -ne 0) { throw 'Could not read ordinary-user credential labels' }
        return [bool]($entries | Select-String -SimpleMatch "Sidravia/ConfigurationCredential/$Reference")
    }

    InstallCore 'install.msi.log'
    $product = Select-String -LiteralPath (Join-Path $PSScriptRoot 'install.msi.log') -Pattern '^Property\(S\): ProductCode = (\{[A-Fa-f0-9-]{36}\})$' | Select-Object -First 1
    if (!$product) { throw 'Windows Installer did not record the installed ProductCode' }
    $productCode = $product.Matches[0].Groups[1].Value
    Copy-Item -LiteralPath $manager -Destination $savedManager
    $pathResult = & $manager path enable | ConvertFrom-Json
    $shellPath = [Environment]::GetEnvironmentVariable('Path', 'User') -split ';'
    if ($LASTEXITCODE -ne 0 -or !$pathResult.ok -or $installed -notin $shellPath) {
        throw 'Could not register the installed command directory in ordinary-user PATH'
    }
    'synthetic-keyring-password' | & $ctl config create --id cleanup-fixture --name Cleanup --profile jlu --username synthetic --password-stdin --password-storage keyring --auto-login=false
    if ($LASTEXITCODE -ne 0) { throw 'Could not seed a synthetic credential through CTL' }
    $record = (Get-Content -Raw $config | ConvertFrom-Json).configurations[0].credentialReference
    if ($record -notmatch '^[0-9a-f]{32}$' -or !(CredentialExists $record)) {
        throw 'Synthetic credential was not written to Windows Credential Manager'
    }
    & $ctl daemon stop
    if ($LASTEXITCODE -ne 0) { throw 'Could not stop the fixture daemon' }
    $null = New-Item -ItemType Directory -Path $logs -Force
    Set-Content -LiteralPath $settings -Value '{"schemaVersion":6}' -Encoding utf8
    Set-Content -LiteralPath $productLog -Value 'synthetic application log'
    Set-Content -LiteralPath $external -Value 'retain synthetic export'
    RunInstaller @('/x', $productCode, '/qn') 'default-remove.msi.log'
    if (!(Test-Path -LiteralPath $config) -or !(CredentialExists $record) -or !(Test-Path -LiteralPath $settings)) {
        throw 'Default MSI removal modified user data'
    }

    function RunFullUninstall([string]$Mode, [string]$Log, [string[]]$Additional = @()) {
        $trace = '"' + (Join-Path $PSScriptRoot $Log) + '"'
        $uninstall = Start-Process $engine -ArgumentList (@('/x', $productCode, '/qf', '/L*v', $trace) + $Additional) -PassThru
        try {
            $dialog = FindWindow 'Uninstall Sidravia'
            $checkbox = FindControl $dialog ([Windows.Automation.ControlType]::CheckBox) ''
            $toggle = $checkbox.GetCurrentPattern([Windows.Automation.TogglePattern]::Pattern)
            if ($toggle.Current.ToggleState -ne [Windows.Automation.ToggleState]::Off) { throw 'Optional cleanup is selected by default' }
            if ($Mode -ne 'keep') {
                $toggle.Toggle()
                if ($toggle.Current.ToggleState -ne [Windows.Automation.ToggleState]::On) { throw 'Cleanup option could not be selected' }
            }
            if ($Mode -eq 'cancel') {
                ClickButton $dialog 'Cancel'
                $expectedExit = 1602
            } else {
                ClickButton $dialog 'Uninstall'
                $expectedExit = 0
                if ($Mode -eq 'rollback') {
                    $expectedExit = 1603
                    $deadline = [DateTime]::UtcNow.AddSeconds(40)
                    $isOK = [Windows.Automation.PropertyCondition]::new(
                        [Windows.Automation.AutomationElement]::NameProperty, 'OK')
                    do {
                        $windows = [Windows.Automation.AutomationElement]::RootElement.FindAll(
                            [Windows.Automation.TreeScope]::Children, [Windows.Automation.Condition]::TrueCondition)
                        foreach ($errorWindow in $windows) {
                            if ($errorWindow.Current.ProcessId -eq $uninstall.Id -or
                                $errorWindow.Current.Name -in 'Sidravia', 'Windows Installer') {
                                $okButton = $errorWindow.FindFirst([Windows.Automation.TreeScope]::Descendants, $isOK)
                                if ($okButton) {
                                    $okButton.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
                                    Start-Sleep -Milliseconds 300
                                }
                            }
                        }
                        Start-Sleep -Milliseconds 150
                    } while (!$uninstall.HasExited -and [DateTime]::UtcNow -lt $deadline)
                }
                if ($Mode -eq 'clean') {
                    $completed = FindWindow 'Sidravia uninstalled' 50
                    ClickButton $completed 'Close'
                }
            }
            if (!$uninstall.WaitForExit(30000) -or $uninstall.ExitCode -ne $expectedExit) {
                throw "Full UI MSI uninstall $Mode did not return $expectedExit"
            }
        } finally {
            if (!$uninstall.HasExited) { $uninstall.Kill() }
            $uninstall.Dispose()
        }
    }

    $shellPath = [Environment]::GetEnvironmentVariable('Path', 'User') -split ';'
    if ((Test-Path -LiteralPath $ctl) -or $installed -in $shellPath) {
        throw 'Default MSI removal retained its executable or managed PATH entry'
    }

    InstallCore 'reinstall.msi.log'
    RunFullUninstall 'cancel' 'cancel-remove.msi.log'
    if (!(Test-Path -LiteralPath $ctl) -or !(Test-Path -LiteralPath $config) -or !(CredentialExists $record)) {
        throw 'Canceling the full UI uninstall modified the installation or user data'
    }
    RunFullUninstall 'keep' 'full-default-remove.msi.log' @('SIDRAVIACLEANUPACCEPTED=1', 'SIDRAVIACLEANUPREQUEST=external', 'SIDRAVIACLEANDATA=1')
    if ((Test-Path -LiteralPath $ctl) -or !(Test-Path -LiteralPath $config) -or
        !(CredentialExists $record) -or !(Test-Path -LiteralPath $settings)) {
        throw 'Full UI default removal did not preserve the user data'
    }
    $upgradePreservedData = $false
    $upgradeFixture = Join-Path $PSScriptRoot 'upgrade-fixture.msi'
    if (Test-Path -LiteralPath $upgradeFixture) {
        InstallCore 'upgrade-source-install.msi.log'
        RunInstaller @('/i', ('"' + $upgradeFixture + '"'), '/qn') 'upgrade.msi.log'
        $upgradeProductCode = '{03EEBA4D-D348-5456-A023-84BDD049F61E}'
        $products = Get-Item -LiteralPath 'HKCU:\SOFTWARE\Sidravia\Installer\Products'
        if ($products.GetValue($productCode) -or !$products.GetValue($upgradeProductCode) -or
            !(Test-Path -LiteralPath $ctl) -or !(Test-Path -LiteralPath $config) -or
            !(Test-Path -LiteralPath $settings) -or !(CredentialExists $record)) {
            throw 'MSI major upgrade did not replace the old product while preserving user data'
        }
        RunInstaller @('/x', $upgradeProductCode, '/qn') 'upgrade-target-remove.msi.log'
        if (!(Test-Path -LiteralPath $config) -or !(Test-Path -LiteralPath $settings) -or !(CredentialExists $record)) {
            throw 'Removing the MSI upgrade fixture did not preserve user data for the remaining tests'
        }
        $upgradePreservedData = $true
    }

    InstallDesktop 'reinstall-for-cleanup.msi.log'
    RunFullUninstall 'clean' 'interactive-remove.msi.log'

    $receipt = Join-Path $local "Sidravia-uninstall\$productCode.json"
    if (!(Test-Path -LiteralPath $receipt)) { throw 'MSI cleanup did not write a current result' }
    Copy-Item $receipt (Join-Path $PSScriptRoot 'uninstall-result.json')
    $result = Get-Content -Raw $receipt | ConvertFrom-Json
    if (!$result.ok -or $result.code -ne 'cleanup_completed') { throw "MSI cleanup returned $($result.code)" }
    if ((Test-Path -LiteralPath $desktop) -or (Test-Path -LiteralPath $config) -or (CredentialExists $record) -or
        (Test-Path -LiteralPath $settings) -or (Test-Path -LiteralPath $productLog) -or
        !(Test-Path -LiteralPath $external)) { throw 'MSI cleanup data scope does not match the request' }
    $before = (ReceiptFingerprint $receipt)
    & $savedManager msi cleanup-data $productCode $result.request
    if ($LASTEXITCODE -ne 1 -or (ReceiptFingerprint $receipt) -ne $before) {
        throw 'A direct invocation outside Windows Installer altered the verified receipt'
    }
    $rolledBack = $false
    $rollbackFixture = Join-Path $PSScriptRoot 'rollback-fixture.msi'
    if (Test-Path -LiteralPath $rollbackFixture) {
        $msiArguments = '"' + $rollbackFixture + '"'
        InstallCore 'rollback-fixture-install.msi.log'
        'synthetic-rollback-password' | & $ctl config create --id rollback-fixture --name Rollback --profile jlu --username synthetic --password-stdin --password-storage keyring --auto-login=false
        if ($LASTEXITCODE -ne 0) { throw 'Could not seed the rollback credential' }
        $rollbackRef = (Get-Content -Raw $config | ConvertFrom-Json).configurations[0].credentialReference
        if (!(CredentialExists $rollbackRef)) { throw 'Rollback credential was not stored' }
        & $ctl daemon stop
        if ($LASTEXITCODE -ne 0) { throw 'Could not stop the rollback daemon' }
        Set-Content -LiteralPath $settings -Value '{"schemaVersion":6}' -Encoding utf8
        RunFullUninstall 'rollback' 'rollback-uninstall.msi.log'
        $rollbackLog = Get-Content -Raw (Join-Path $PSScriptRoot 'rollback-uninstall.msi.log')
        if ($rollbackLog -notmatch 'CustomAction FixtureAbortUninstall returned actual error code 2' -or
            !(Test-Path -LiteralPath $ctl) -or !(Test-Path -LiteralPath $config) -or
            !(Test-Path -LiteralPath $settings) -or !(CredentialExists $rollbackRef) -or
            (ReceiptFingerprint $receipt) -ne $before) {
            throw 'Failed full UI uninstall did not preserve the installed product, user data and prior receipt'
        }
        $rolledBack = $true
    }
    [pscustomobject]@{
        passed = $true
        session = (Get-Process -Id $PID).SessionId
        architecture = $env:PROCESSOR_ARCHITECTURE
        defaultPreservedData = $true
        fullUIDefaultPreservedData = $true
        canceledSelectionPreservedData = $true
        fullUIRemovedData = $true
        fullUIRemovedDesktop = $true
        credentialManagerVerified = $true
        ownedPathRemoved = $true
        directReplayRejected = $true
        failedTransactionPreservedData = $rolledBack
        majorUpgradePreservedData = $upgradePreservedData
    } | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $PSScriptRoot 'native-result.json')
    exit 0
} catch {
    if ($local) {
        $receiptDir = Join-Path $local 'Sidravia-uninstall'
        if (Test-Path -LiteralPath $receiptDir) {
            Get-ChildItem -LiteralPath $receiptDir -File | ForEach-Object {
                Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $PSScriptRoot ($_.Name + '.json'))
            }
        }
    }
    Write-Host $_
    exit 1
} finally {
    Stop-Transcript
}
