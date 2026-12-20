#!/usr/bin/env bash
set -euo pipefail
root=$(cd "$(dirname "$0")/../../.." && pwd)
out=${1:?absolute new output directory}
go_executable=${2:?fixed Go executable}
flutter_executable=${3:?fixed Flutter executable}
ndk=${4:?absolute Android NDK r28c directory}
shift 4
if (( $# > 1 )) || [[ $# == 1 && $1 != --offline ]]; then
    echo "expected only optional --offline after NDK directory" >&2
    exit 2
fi
[[ "$out" = /* ]]
grep -qx 'Pkg.Revision = 28.2.13676358' "$ndk/source.properties"
mkdir "$out"
mkdir -p "$out"/{assets,jni/x86_64}
cd "$root"
git diff --quiet
git diff --cached --quiet
commit=$(git rev-parse HEAD)
# Match the embedded Core's probe version instead of the shared pubspec placeholder.
version=$(awk -F'"' '/^[[:space:]]*ProductVersion[[:space:]]*=/ {print $2}' cmd/sidravia-android/main_android.go)
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+[-.a-zA-Z0-9]*$ ]] || {
    echo "cannot identify the Android Core probe version" >&2
    exit 1
}
CC="$ndk/toolchains/llvm/prebuilt/linux-x86_64/bin/x86_64-linux-android24-clang" \
    GOOS=android GOARCH=amd64 CGO_ENABLED=1 "$go_executable" build -mod=readonly -trimpath -buildmode=c-shared \
    -ldflags="-X main.BuildID=$commit" \
    -o "$out/jni/x86_64/libsidravia_core.so" ./cmd/sidravia-android
python3 - "$out/assets/mock-profile.json" <<'PY'
import json
import sys
from pathlib import Path
profile = json.loads(Path('internal/connection/profile/data/jlu-compat-520d.json').read_text())
profile.update(institutionProfileId='mock', displayName='Wi-Fi 测试')
profile.pop('announcement', None)
settings = profile['institutionProtocolConfiguration']
settings.update(serverAddress='10.0.2.2', heartbeatInterval='250ms')
settings.pop('serverFallbackIPv4', None)
Path(sys.argv[1]).write_text(json.dumps(profile))
PY
cd gui
"$flutter_executable" pub get --enforce-lockfile "$@"
SIDRAVIA_ANDROID_FIXTURE="$out" "$flutter_executable" build apk --debug --target-platform android-x64 \
    --no-pub --build-name "$version"
cp build/app/outputs/flutter-apk/app-debug.apk "$out/sidravia-mock.apk"
git diff --quiet
git diff --cached --quiet
test "$(git rev-parse HEAD)" = "$commit"
sha256sum "$out/sidravia-mock.apk"
