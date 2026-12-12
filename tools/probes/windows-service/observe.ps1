$ErrorActionPreference = 'Stop'
if (!$env:SIDRAVIA_TEST_MACHINE_MSI_DIR -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted') { throw 'Missing hosted installation' }
go test -json -tags sidravia_scm_pipe_probe -count=1 -timeout 120s -run '^Test(InstalledPipe|RegistrationPermissions)$' ./internal/background/winservice > service-receipt/probe.jsonl
if ($LASTEXITCODE -ne 0) { throw 'Native service probe failed' }
