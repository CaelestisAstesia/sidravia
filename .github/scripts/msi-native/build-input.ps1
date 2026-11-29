param(
    [Parameter(Mandatory)][string]$Architecture,
    [Parameter(Mandatory)][string]$Output
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$expected = @{amd64='AMD64'; arm64='ARM64'}[$Architecture]
$flutterArch = @{amd64='x64'; arm64='arm64'}[$Architecture]
if ($env:PROCESSOR_ARCHITECTURE -cne $expected -or
    [Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant() -cne $flutterArch) {
    throw 'Builder architecture is not native'
}
git diff --exit-code $env:MSI_CANDIDATE HEAD -- . ':(exclude).github/scripts/msi-native' ':(exclude).github/workflows/msi-production-native.yml'
$fixture = (New-Item -ItemType Directory -Path (Join-Path $env:RUNNER_TEMP 'fixture-source')).FullName
git archive --format=zip --output (Join-Path $fixture 'source.zip') $env:MSI_CANDIDATE
Expand-Archive -LiteralPath (Join-Path $fixture 'source.zip') -DestinationPath (Join-Path $fixture 'source')
$fixture = Join-Path $fixture 'source'
python "$PSScriptRoot/fixture_source.py" --root $fixture --test-public-key $env:FIXTURE_PUBLIC_KEY
$sdk = Join-Path $env:RUNNER_TEMP 'flutter-msi'
git clone --depth 1 --branch 3.47.0 https://github.com/flutter/flutter.git $sdk
if ((git -C $sdk rev-parse HEAD) -cne '4cf24164269a5ebf0c16a028a00727d0e77bbb05') { throw 'Unexpected Flutter framework commit' }
$flutter = Join-Path $sdk 'bin/flutter.bat'
$out = (New-Item -ItemType Directory -Path $Output).FullName
foreach ($lane in 'official','fixture') { $null = New-Item -ItemType Directory -Path (Join-Path $out $lane) }
Push-Location gui
try { & $flutter pub get --enforce-lockfile } finally { Pop-Location }
foreach ($version in '0.6.0-rc.1','0.6.0') {
    $buildNumber = go run -mod=readonly ./tools/build --windows-build-number $version
    Push-Location gui
    try {
        & $flutter build windows --release --no-pub --target lib/main.dart --build-name $version --build-number $buildNumber
        $gui = (Resolve-Path "build/windows/$flutterArch/runner/Release").Path
        $info = (Get-Item -LiteralPath (Join-Path $gui 'Sidravia.exe')).VersionInfo
        if ($info.ProductVersion -cne "$version+$buildNumber" -or $info.FilePrivatePart -ne [int]$buildNumber) {
            throw "Wrong Flutter product version for $version"
        }
    } finally { Pop-Location }
    $shared = @('run','-mod=readonly','./tools/build','--version',$version,'--build-id',$env:MSI_CANDIDATE,
                '--target',"windows-$Architecture",'--installer-input','msi','--gui-directory',$gui)
    & go @shared --output (Join-Path "$out/official" $version)
    Push-Location $fixture
    try { & go @shared --output (Join-Path "$out/fixture" $version) } finally { Pop-Location }
}
go test -c -o "$out/msi-lock.test.exe" ./internal/update/internal/msi
go test -c -o "$out/msi-handoff.test.exe" ./internal/update
Set-Content -LiteralPath (Join-Path $out 'source-commit.txt') -Value $env:MSI_CANDIDATE -Encoding Ascii
