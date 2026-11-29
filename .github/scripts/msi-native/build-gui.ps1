param([Parameter(Mandatory)][string]$Architecture, [Parameter(Mandatory)][string]$Output)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$candidate = '5919caa9136a774d11d7a24fb88015d03f8450aa'
$framework = '4cf24164269a5ebf0c16a028a00727d0e77bbb05'
$expected = @{amd64='AMD64'; arm64='ARM64'}[$Architecture]
$flutterArch = @{amd64='x64'; arm64='arm64'}[$Architecture]
if ($env:PROCESSOR_ARCHITECTURE -cne $expected -or
    [Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToUpperInvariant() -cne $flutterArch.ToUpperInvariant()) {
    throw 'Builder architecture is not native'
}
git diff --exit-code $candidate HEAD -- . ':(exclude).github/scripts/msi-native' ':(exclude).github/workflows/msi-native-acceptance.yml'
$sdk = Join-Path $env:RUNNER_TEMP 'flutter-msi'
git clone --depth 1 --branch 3.47.0 https://github.com/flutter/flutter.git $sdk
if ((git -C $sdk rev-parse HEAD) -cne $framework) { throw 'Unexpected Flutter framework commit' }
$flutter = Join-Path $sdk 'bin/flutter.bat'
$out = (New-Item -ItemType Directory -Path $Output).FullName
Push-Location gui
try {
    & $flutter pub get --enforce-lockfile
    foreach ($version in '0.6.0-rc.1','0.6.0') {
        & $flutter build windows --release --no-pub --target lib/main.dart --build-name $version --build-number 1
        $runtime = (Resolve-Path "build/windows/$flutterArch/runner/Release").Path
        $image = Join-Path $runtime 'Sidravia.exe'
        if ((Get-Item -LiteralPath $image).VersionInfo.ProductVersion -cne ($version + '+1')) {
            throw "Wrong Flutter product version for $version"
        }
        Copy-Item -LiteralPath $runtime -Destination (Join-Path $out $version) -Recurse
    }
} finally { Pop-Location }
Set-Content -LiteralPath (Join-Path $out 'source-commit.txt') -Value $candidate -Encoding Ascii
