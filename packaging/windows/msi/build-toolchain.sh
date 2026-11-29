#!/usr/bin/env bash
set -euo pipefail

# Build the reviewed Wixl snapshot and its native inspection tools inside Fedora.
source_commit=fa7662a9fb5d2c5e93c9710c68f1a7f03affcfe8
bats_commit=ce5ca2802fabe5dc38393240cd40e20f8928d3b0
output=$(realpath -m "$1")
mkdir "$output"
cd "$output"
curl --fail --silent --show-error --retry 3 --location \
    "https://codeload.github.com/GNOME/msitools/tar.gz/$source_commit" --output msitools.tar.gz
curl --fail --silent --show-error --retry 3 --location \
    "https://codeload.github.com/bats-core/bats-core/tar.gz/$bats_commit" --output bats.tar.gz
sha256sum --check --strict <<'CHECKSUMS'
94b8acfc0cb47f948809b4fde1a88f8c0dd76fff247152307962bb4e2df8d42e  msitools.tar.gz
b2dafb434d40f21ba75e0f34e75594aef1441f5458e3d38373a46dbb12bc11d3  bats.tar.gz
CHECKSUMS
mkdir source
tar -xzf msitools.tar.gz --strip-components=1 -C source
mkdir -p source/subprojects/bats-core
tar -xzf bats.tar.gz --strip-components=1 -C source/subprojects/bats-core
printf '%s\n' "0.106-${source_commit:0:7}" > source/.tarball-version
meson setup build source
meson compile -C build wixl msiinfo msibuild msiextract
test "$(build/tools/wixl/wixl --version)" = 0.106-fa7662a
