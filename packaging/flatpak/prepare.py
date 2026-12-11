"""Prepare an offline application payload and pinned Flatpak builder manifest."""
import argparse
import hashlib
import json
from pathlib import Path, PurePosixPath
import subprocess
import tarfile


APP_ID = 'io.github.CaelestisAstesia.Sidravia'
SHARED_MODULES = '34add58f536223b780a3c9f077980cdaa51fc81f'


def unpack_gui(archive: Path, destination: Path) -> None:
    with tarfile.open(archive, mode='r:xz') as bundle:
        members = bundle.getmembers()
        roots = {PurePosixPath(member.name).parts[0] for member in members}
        if len(roots) != 1:
            raise ValueError('expected one portable application directory')
        bundle.extractall(destination, filter='data')
    unpacked = destination / roots.pop()
    for path in unpacked.iterdir():
        path.rename(destination / path.name)
    unpacked.rmdir()
    layout = destination / 'sidravia.layout'
    if layout.read_bytes() != b'sidravia-layout-v1 portable gui\n':
        raise ValueError('expected a Linux portable GUI payload')
    layout.write_bytes(b'sidravia-layout-v1 installed\n')
    # These describe the portable installation and do not own the exported app.
    for name in ('sidraviamanager', 'sidravia-files.json', 'data/linux-portable.md'):
        (destination / name).unlink()
    build_info = destination / 'BUILD-INFO.txt'
    build_info.write_text(''.join(
        line for line in build_info.read_text().splitlines(keepends=True)
        if not line.rstrip().endswith('  sidraviamanager')
    ))


def prepare(archive: Path, receipt_path: Path, output: Path) -> None:
    receipt = json.loads(receipt_path.read_text())
    with archive.open('rb') as stream:
        digest = hashlib.file_digest(stream, 'sha256').hexdigest()
    if (
        receipt.get('artifactHashes', {}).get(archive.name) != digest
        or receipt.get('source_unchanged') is not True
        or receipt.get('source', {}).get('dirty') is not False
        or receipt.get('source', {}).get('commit') != receipt.get('buildId')
        or receipt.get('target') != 'linux-amd64'
        or receipt.get('payloadKind') != 'gui'
        or receipt.get('sourceContents') != 'passed'
        or receipt.get('productOwnership') != 'passed'
    ):
        raise ValueError('expected a verified x86_64 GUI archive and matching clean producer receipt')

    output.mkdir()
    payload = output / 'payload'
    payload.mkdir()
    unpack_gui(archive, payload)
    shared = output / 'shared-modules'
    subprocess.run(['git', 'clone', '--no-checkout', 'https://github.com/flathub/shared-modules.git', shared], check=True)
    subprocess.run(['git', 'checkout', '--detach', SHARED_MODULES], cwd=shared, check=True)
    launcher = output / 'sidravia'
    launcher.write_text('#!/bin/sh\nexec /app/lib/sidravia/sidravia_gui "$@"\n')
    desktop = output / f'{APP_ID}.desktop'
    desktop.write_text(
        '[Desktop Entry]\nName=Sidravia\nType=Application\nExec=sidravia\n'
        f'Icon={APP_ID}\nCategories=Network;\n'
    )
    manifest = {
        'app-id': APP_ID,
        'runtime': 'org.gnome.Platform',
        'runtime-version': '51',
        'sdk': 'org.gnome.Sdk',
        'command': 'sidravia',
        'finish-args': [
            '--socket=wayland',
            '--share=network',
            '--device=dri',
            '--talk-name=org.kde.StatusNotifierWatcher',
        ],
        'modules': [
            'shared-modules/libayatana-appindicator/libayatana-appindicator-gtk3.json',
            {
                'name': 'sidravia',
                'buildsystem': 'simple',
                'build-options': {'strip': False, 'no-debuginfo': True},
                'build-commands': [
                    'install -d /app/lib/sidravia',
                    'cp -a payload/. /app/lib/sidravia/',
                    'install -Dm755 sidravia /app/bin/sidravia',
                    f'install -Dm644 {desktop.name} /app/share/applications/{desktop.name}',
                    f'install -Dm644 payload/data/icons/sidravia.png /app/share/icons/hicolor/256x256/apps/{APP_ID}.png',
                ],
                'sources': [
                    {'type': 'dir', 'path': 'payload', 'dest': 'payload'},
                    {'type': 'file', 'path': launcher.name},
                    {'type': 'file', 'path': desktop.name},
                ],
            },
        ],
    }
    (output / f'{APP_ID}.json').write_text(json.dumps(manifest, indent=2) + '\n')


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('archive', type=Path)
    parser.add_argument('receipt', type=Path)
    parser.add_argument('output', type=Path)
    args = parser.parse_args()
    prepare(args.archive, args.receipt, args.output)


if __name__ == '__main__':
    main()
