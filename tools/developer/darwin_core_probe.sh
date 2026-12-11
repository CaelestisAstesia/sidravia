#!/usr/bin/env bash
set -euo pipefail
test "$(uname -s)" = Darwin
test "$(uname -m)" = arm64
temp=$(mktemp -d "${RUNNER_TEMP:-/tmp}/sidravia-macos.XXXXXXXX")
trap 'rm -rf -- "$temp"' EXIT
printf 'source=%s arch=%s macOS=%s\n' "$(git rev-parse HEAD)" "$(uname -m)" "$(sw_vers -productVersion)"
go build -trimpath -o "$temp/" ./cmd/sidraviad ./cmd/sidraviactl
printf 'sidravia-layout-v1 portable core\n' > "$temp/sidravia.layout"
file "$temp/sidraviad" "$temp/sidraviactl"
"$temp/sidraviactl" --help
"$temp/sidraviactl" daemon status
started_daemon=0
"$temp/sidraviad" >"$temp/daemon.log" 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; rm -rf -- "$temp"' EXIT
for ((attempt = 0; attempt < 50; attempt++)); do
    if ! kill -0 "$pid" 2>/dev/null; then break; fi
    if [[ -e "$temp/runtime/runtime.json" ]]; then
        started_daemon=1
        break
    fi
    sleep .1
done
if ((started_daemon)); then
    "$temp/sidraviactl" daemon status
    kill -TERM "$pid"
    wait "$pid"
    test ! -e "$temp/runtime/runtime.json"
    printf 'daemon=ready_then_clean_stop\n'
else
    if kill -0 "$pid" 2>/dev/null; then
        printf 'daemon=no_readiness_within_deadline\n'
        exit 1
    fi
    status=0
    wait "$pid" || status=$?
    test "$status" -ne 0
    test ! -e "$temp/runtime/runtime.json"
    printf 'daemon=unsupported_or_startup_failed exit=%s\n' "$status"
    cat "$temp/daemon.log"
fi
