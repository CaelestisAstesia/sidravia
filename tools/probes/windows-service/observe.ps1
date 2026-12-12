$ErrorActionPreference = 'Stop'
if (!$env:SIDRAVIA_TEST_MACHINE_MSI_DIR -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted') { throw 'Missing hosted installation' }
go test -json -count=1 -run '^Test(InstalledControllerInput|OperatorControlPermissions|OperatorGrantRequiresConfirmation|OperatorRevocationAfterCrash)$' ./internal/background/winservice > operator.jsonl
if ($LASTEXITCODE) { exit $LASTEXITCODE }
$env:PYTHONPATH = 'tools/developer'
python -c "from windows_go_receipt import verify_events; from pathlib import Path; verify_events(Path('operator.jsonl').read_bytes(),'sidravia/internal/background/winservice',{'TestInstalledControllerInput':(), 'TestOperatorControlPermissions':(), 'TestOperatorGrantRequiresConfirmation':(), 'TestOperatorRevocationAfterCrash':()})"
if ($LASTEXITCODE) { exit $LASTEXITCODE }
go test -json -count=1 -run '^TestMachineServiceState$' ./internal/background/serviceswitch > control.jsonl
if ($LASTEXITCODE) { exit $LASTEXITCODE }
python -c "from windows_go_receipt import verify_events; from pathlib import Path; verify_events(Path('control.jsonl').read_bytes(),'sidravia/internal/background/serviceswitch',{'TestMachineServiceState':()})"
if ($LASTEXITCODE) { exit $LASTEXITCODE }
go test -json -tags sidravia_scm_pipe_probe -count=1 -timeout 210s -run '^Test(InstalledPipe|RegistrationPermissions)$' ./internal/background/winservice > service-receipt/probe.jsonl
if ($LASTEXITCODE -ne 0) { throw 'Native service probe failed' }
