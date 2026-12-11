#!/usr/bin/env bash
set -euo pipefail
test "$(uname -s)" = Darwin
test "$(uname -m)" = arm64
temp=$(mktemp -d "${RUNNER_TEMP:-/tmp}/sidravia-macos.XXXXXXXX")
temp=$(cd "$temp" && pwd -P)
daemon=
mock=
cleanup() {
    for pid in "$daemon" "$mock"; do
        [[ -n "$pid" ]] || continue
        kill -TERM "$pid" 2>/dev/null || true
        wait "$pid" 2>/dev/null || true
    done
    rm -rf -- "$temp"
}
trap cleanup EXIT
printf 'source=%s arch=%s macOS=%s\n' "$(git rev-parse HEAD)" "$(uname -m)" "$(sw_vers -productVersion)"
go build -trimpath -o "$temp/" ./cmd/sidraviad ./cmd/sidraviactl
printf 'sidravia-layout-v1 portable core\n' > "$temp/sidravia.layout"
mkdir "$temp/institution-profiles"
python3 - "$temp" <<'PY'
from pathlib import Path
import json, sys
root = Path(sys.argv[1])
profile = json.loads(Path('internal/connection/profile/data/jlu.json').read_text())
options = profile['institutionProtocolConfiguration']
options.update(serverAddress='127.0.0.1', serverPort=41440, heartbeatInterval='250ms')
options.pop('serverFallbackIPv4', None)
(root / 'institution-profiles/jlu.json').write_text(json.dumps(profile))
accounts = json.loads(Path('tools/drcom520d_mock_server/examples/accounts.json').read_text())
accounts['accounts'][0]['expected_ipv4'] = '127.0.0.1'
(root / 'accounts.json').write_text(json.dumps(accounts))
PY
printf '%s\n' '{"schemaVersion":1,"reportedMAC":"02:00:00:00:00:01","hostName":"macos-fixture"}' > "$temp/override.json"
PYTHONPATH="$PWD/tools/drcom520d_mock_server/src" python3 -B -m drcom520d_mock_server \
    --accounts "$temp/accounts.json" --listen-host 127.0.0.1 --port 41440 \
    --ready-file "$temp/mock.ready" --trace-file "$temp/mock.jsonl" >"$temp/mock.log" 2>&1 &
mock=$!
"$temp/sidraviad" >"$temp/daemon.log" 2>&1 &
daemon=$!
for ((attempt = 0; attempt < 50; attempt++)); do
    if [[ -e "$temp/runtime/runtime.json" && -e "$temp/mock.ready" ]]; then break; fi
    if ! kill -0 "$daemon" 2>/dev/null || ! kill -0 "$mock" 2>/dev/null; then
        cat "$temp/daemon.log"
        exit 1
    fi
    sleep .1
done
test -e "$temp/mock.ready"
test "$(stat -f %Lp "$temp/runtime/runtime.json")" = 600
test "$(stat -f %Lp "$temp/runtime/runtime.json.lock")" = 600
test "$(stat -f %u "$temp/runtime/runtime.json.lock")" = "$(id -u)"
concurrent_status=0
"$temp/sidraviad" >"$temp/concurrent.log" 2>&1 || concurrent_status=$?
test "$concurrent_status" -ne 0
ctl=("$temp/sidraviactl")
"${ctl[@]}" daemon status
"${ctl[@]}" network interfaces
printf '%s\n' local-test-password | "${ctl[@]}" config create --id probe --profile jlu --username student-test \
    --password-stdin --password-storage plaintext --allow-insecure-storage \
    --protocol-override-file "$temp/override.json" --interface-id lo0 --local-ipv4 127.0.0.1
"${ctl[@]}" auth start --config probe
for ((attempt = 0; attempt < 50; attempt++)); do
    "${ctl[@]}" auth list >"$temp/session"
    if grep -q authenticated "$temp/session"; then break; fi
    sleep .1
done
grep -q authenticated "$temp/session"
sleep 2
"${ctl[@]}" auth stop --config probe
"${ctl[@]}" daemon stop
wait "$daemon"
daemon=
test ! -e "$temp/runtime/runtime.json"
kill -TERM "$mock"
wait "$mock"
mock=
python3 - "$temp/mock.jsonl" <<'PY'
from pathlib import Path
import json, sys
events = [json.loads(line) for line in Path(sys.argv[1]).read_text().splitlines()]
metrics = next(row['details'] for row in events if row['event'] == 'metrics')
assert metrics['logins_succeeded'] == 1 and metrics['keepalives_accepted'] >= 4, metrics
assert any(row['event'] == 'session_removed' and row['details'].get('reason') == 'logout_success' for row in events)
assert metrics['active_sessions'] == 0
print(json.dumps({'login': metrics['logins_succeeded'], 'keepalives': metrics['keepalives_accepted'], 'logout': True,
                  'runtimeRecordRemoved': True, 'singleton': True}))
PY
