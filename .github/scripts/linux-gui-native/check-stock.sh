#!/usr/bin/env bash
set -euo pipefail

read -r image arch < runner-provenance/image.txt
test "$arch" = "$ARCH"
mkdir -p fixture/legacy native-evidence
cp historical/* fixture/legacy/
cp candidate/gui/* .github/scripts/linux-gui-native/{check.py,bus.conf} \
  tools/developer/functional_linux_packages.py fixture/

owner=
cleanup() {
  local state label
  if [[ -z "$owner" ]]; then
    return
  fi
  if podman container exists "$owner"; then
    label="$(podman inspect --format '{{index .Config.Labels "io.sidravia.acceptance.owner"}}' "$owner")"
    if [[ "$label" == "$owner" ]]; then
      timeout 20s podman rm --force "$owner" || true
    fi
  fi
  state=0
  podman container exists "$owner" || state=$?
  owner=
  if [[ "$state" == 1 ]]; then
    printf '{"containerRemoved":true}\n' > "$evidence/cleanup.json"
  else
    printf '{"containerRemoved":false}\n' > "$evidence/cleanup.json"
    return 1
  fi
}
trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT

result=0
for flow in clean upgrade; do
  evidence="$PWD/native-evidence/$flow"
  mkdir "$evidence"
  owner="sidravia-gui-$(cat /proc/sys/kernel/random/uuid)"
  options=()
  if [[ "$flow" == upgrade ]]; then
    options+=(--upgrade-from-public-0.6)
  fi
  timeout 360s podman run --rm --init --pull=never --network none --pid private --cgroupns private \
    --cap-add SYS_PTRACE --label "io.sidravia.acceptance.owner=$owner" --name "$owner" \
    -v "$PWD/fixture:/fixture:ro,Z" -v "$evidence:/evidence:rw,Z" "$image" \
    python3 /fixture/check.py "$ARCH" "$FLAVOR" "$(readlink /proc/self/ns/pid)" "$(readlink /proc/self/ns/net)" \
    "${options[@]}" || result=1
  cleanup
done
exit "$result"
