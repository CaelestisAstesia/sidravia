param([switch]$SetupOnly)
$ErrorActionPreference = 'Stop'
if (!$env:SIDRAVIA_TEST_MACHINE_MSI_DIR -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted') { throw 'Missing hosted installation' }
go test -v -count=1 -run '^Test(ServiceDataPaths|OperatorRejectsExternalTarget|OperatorConfirmationBindsTarget)$' ./internal/installation/layout ./cmd/sidraviamanager
if ($LASTEXITCODE) { exit $LASTEXITCODE }
go test -json -count=1 -run '^Test(InstalledControllerInput|GrantTransactionInterruption|OperatorControlPermissions|OperatorGrantRequiresConfirmation|OperatorRevocationAfterCrash)$' ./internal/background/winservice > service-receipt/operator.jsonl
if ($LASTEXITCODE) { exit $LASTEXITCODE }
$env:PYTHONPATH = 'tools/developer'
go test -json -count=1 -run '^TestMachineServiceState$' ./internal/background/serviceswitch > control.jsonl
if ($LASTEXITCODE) { exit $LASTEXITCODE }
python -c "from windows_go_receipt import verify_events; from pathlib import Path; verify_events(Path('control.jsonl').read_bytes(),'sidravia/internal/background/serviceswitch',{'TestMachineServiceState':()})"
if ($LASTEXITCODE) { exit $LASTEXITCODE }
go test -json -count=1 -run '^TestRegistrationMustBeAbsent$' ./internal/installation/msi > msi.jsonl
if ($LASTEXITCODE) { exit $LASTEXITCODE }
python -c "from windows_go_receipt import verify_events; from pathlib import Path; verify_events(Path('msi.jsonl').read_bytes(),'sidravia/internal/installation/msi',{'TestRegistrationMustBeAbsent':()})"
if ($LASTEXITCODE) { exit $LASTEXITCODE }
go test -json -count=1 -run '^TestNativePathTransactionRollsBackOtherKeyAndRetries$' ./internal/installation/shellintegration > shellintegration.jsonl
if ($LASTEXITCODE) { exit $LASTEXITCODE }
python -c "from windows_go_receipt import verify_events; from pathlib import Path; verify_events(Path('shellintegration.jsonl').read_bytes(),'sidravia/internal/installation/shellintegration',{'TestNativePathTransactionRollsBackOtherKeyAndRetries':()})"
if ($LASTEXITCODE) { exit $LASTEXITCODE }
go test -json -count=1 -run '^TestOperatorRegistrationCodes$' ./cmd/sidraviamanager > OperatorRegistrationCodes.jsonl
if ($LASTEXITCODE) { exit $LASTEXITCODE }
python -c "from windows_go_receipt import verify_events; from pathlib import Path; verify_events(Path('OperatorRegistrationCodes.jsonl').read_bytes(),'sidravia/cmd/sidraviamanager',{'TestOperatorRegistrationCodes':()})"
if ($LASTEXITCODE) { exit $LASTEXITCODE }
go test -json -count=1 -run '^TestOperatorRegistrationPreflight$' ./internal/background/winservice > OperatorRegistrationPreflight.jsonl
if ($LASTEXITCODE) { exit $LASTEXITCODE }
python -c "from windows_go_receipt import verify_events; from pathlib import Path; verify_events(Path('OperatorRegistrationPreflight.jsonl').read_bytes(),'sidravia/internal/background/winservice',{'TestOperatorRegistrationPreflight':()})"
if ($LASTEXITCODE) { exit $LASTEXITCODE }
$selector = if ($SetupOnly) { '^Test(InstalledSetup|RegistrationPermissions)$' } else { '^Test(InstalledPipe|RegistrationPermissions)$' }
go test -json -tags sidravia_scm_pipe_probe -count=1 -timeout 390s -run $selector ./internal/background/winservice > service-receipt/probe.jsonl
if ($LASTEXITCODE -ne 0) { throw 'Native service probe failed' }
