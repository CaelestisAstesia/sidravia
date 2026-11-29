param([Parameter(Mandatory)][ValidateSet('amd64', 'arm64')][string]$Architecture)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$expected = @{amd64='X64'; arm64='Arm64'}[$Architecture]
$framework = '4cf24164269a5ebf0c16a028a00727d0e77bbb05'
$flutterArch = $expected.ToLowerInvariant()
if ([Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString() -cne $expected -or
    (go env GOARCH) -cne $Architecture) {
    throw 'Builder architecture is not native'
}
git diff --exit-code $env:SIDRAVIA_CANDIDATE HEAD -- . ':(exclude).github/scripts/windows-desktop-native' ':(exclude).github/workflows/windows-desktop-native.yml'
$record = New-Item -ItemType Directory desktop-evidence
[ordered]@{
    productCommit = $env:SIDRAVIA_CANDIDATE
    workflowCommit = (git rev-parse HEAD)
    architecture = $Architecture
    flutterFramework = $framework
    go = (go version)
} | ConvertTo-Json | Set-Content (Join-Path $record.FullName 'source.json') -Encoding utf8
$sdk = Join-Path $env:RUNNER_TEMP 'flutter-desktop-native'
git clone --depth 1 --branch 3.47.0 https://github.com/flutter/flutter.git $sdk
if ((git -C $sdk rev-parse HEAD) -cne $framework) { throw 'Unexpected Flutter framework' }
$flutter = Join-Path $sdk 'bin/flutter.bat'
$fixture = (Resolve-Path '.github/scripts/windows-desktop-native/announcement.dart').Path
Push-Location gui
try {
    & $flutter pub get --enforce-lockfile
    & $flutter build windows --release --no-pub --target lib/main.dart --build-name 0.6.0 --build-number 1
    $runtime = (Resolve-Path "build/windows/$flutterArch/runner/Release").Path
    Copy-Item -LiteralPath $runtime -Destination ../desktop-portable -Recurse
    & $flutter build windows --release --no-pub --target $fixture --build-name 0.6.0 --build-number 1
    Copy-Item -LiteralPath $runtime -Destination ../announcement-fixture -Recurse
} finally { Pop-Location }
$env:CGO_ENABLED = '0'
$linker = "-X main.ProductVersion=0.6.0 -X main.BuildID=$env:SIDRAVIA_CANDIDATE"
foreach ($executable in 'sidraviad','sidraviactl') {
    go build -mod=readonly -trimpath -ldflags $linker -o "desktop-portable/$executable.exe" "./cmd/$executable"
}
New-Item -ItemType File desktop-portable/sidravia.portable | Out-Null
git diff --exit-code HEAD --
