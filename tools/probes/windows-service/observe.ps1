$ErrorActionPreference = 'Stop'
if (!$env:SIDRAVIA_TEST_MACHINE_MSI_DIR -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted') { throw 'Missing hosted installation' }
$lines = go test -tags sidravia_scm_pipe_probe -count=1 -v -timeout 120s -run '^Test(InstalledPipe|RegistrationPermissions)$' ./internal/background/winservice
$code = $LASTEXITCODE
$lines
if ($code -ne 0) { throw 'Native service probe failed' }
foreach ($case in 'InstalledPipe','RegistrationPermissions') {
    if (!($lines -match "^--- PASS: Test$case ")) { throw "Missing result for $case" }
}
