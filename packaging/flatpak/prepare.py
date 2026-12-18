"""Build an x86-64 Flatpak from the exact verified Linux GUI distribution."""
import argparse
import hashlib
import json
import os
import re
import shutil
import sys
from pathlib import Path, PurePosixPath
import subprocess
import tarfile


APP_ID = 'io.github.CaelestisAstesia.Sidravia'
SHARED_MODULES = '34add58f536223b780a3c9f077980cdaa51fc81f'
ARCH = 'x86_64'
TARGET = 'linux-amd64'
PLATFORM = 'org.gnome.Platform'
SDK = 'org.gnome.Sdk'
RUNTIME_VERSION = '51'
RUNTIME_REPO = 'https://dl.flathub.org/repo/flathub.flatpakrepo'
PLATFORM_COMMIT = '8a9da6c33712e25ca19b00950ae08398bdee6c15a9877caf8090679682cd3817'
SDK_COMMIT = 'f45203fbce2f824d6a96799847a8705714bcdd596a2607d1e78c627e222d378c'
BUILDER_VERSION = 'flatpak-builder-1.4.12'
REPO = Path(__file__).resolve().parents[2]

sys.path.insert(0, str(REPO / 'tools/developer'))
from verify_distribution import verify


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


def sha256(path: Path) -> str:
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def git_identity() -> str:
    if subprocess.check_output(['git', 'status', '--porcelain'], cwd=REPO).strip():
        raise ValueError('Flatpak source checkout must be clean')
    return subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=REPO, text=True).strip()


def verify_input(args: argparse.Namespace) -> str:
    if git_identity() != args.build_id:
        raise ValueError('checkout does not match the expected product SHA')
    archive = args.archive.resolve()
    if archive.name != f'sidravia-v{args.version}-{args.target}-gui-portable.tar.xz':
        raise ValueError('archive name does not match the expected version and target')
    if sha256(archive) != args.archive_sha256:
        raise ValueError('archive SHA-256 differs from the expected input')
    original = args.receipt.read_bytes()
    receipt = json.loads(original)
    verified = verify(archive.parent, REPO, args.target, args.version, args.build_id,
                      args.gui_directory.resolve(), args.go)
    if (
        verified['artifactHashes'].get(archive.name) != args.archive_sha256
        or receipt.get('artifactHashes') != verified['artifactHashes']
        or receipt.get('source_unchanged') is not True
        or receipt.get('source', {}).get('dirty') is not False
        or receipt.get('source', {}).get('commit') != args.build_id
        or receipt.get('buildId') != args.build_id
        or receipt.get('version') != args.version
        or receipt.get('target') != args.target
        or receipt.get('payloadKind') != 'gui'
        or receipt.get('sourceContents') != 'passed'
        or receipt.get('productOwnership') != 'passed'
        or receipt.get('productOwnershipSha256') != verified['productOwnershipSha256']
    ):
        raise ValueError('original production receipt did not match the verified distribution')
    return hashlib.sha256(original).hexdigest()


def prepare(archive: Path, expected_hash: str, output: Path) -> Path:
    output.mkdir()
    payload = output / 'payload'
    payload.mkdir()
    archive_copy = output / archive.name
    shutil.copyfile(archive, archive_copy)
    if sha256(archive_copy) != expected_hash:
        raise ValueError('portable archive changed during staging')
    unpack_gui(archive_copy, payload)
    archive_copy.unlink()
    shared = output / 'shared-modules'
    subprocess.run(['git', 'clone', '--filter=blob:none', '--no-checkout', 'https://github.com/flathub/shared-modules.git', shared], check=True)
    subprocess.run(['git', 'checkout', '--detach', SHARED_MODULES], cwd=shared, check=True)
    launcher = output / 'sidravia'
    launcher.write_text('#!/bin/sh\nexec /app/lib/sidravia/sidravia_gui "$@"\n')
    desktop = output / f'{APP_ID}.desktop'
    desktop.write_text(
        '[Desktop Entry]\nName=Sidravia\nType=Application\nExec=sidravia\n'
        f'Icon={APP_ID}\nCategories=Network;\n'
    )
    metadata = output / f'{APP_ID}.metainfo.xml'
    shutil.copyfile(Path(__file__).with_name(metadata.name), metadata)
    subprocess.run(['appstreamcli', 'validate', '--no-net', '--strict', metadata], check=True)
    descriptor = {
        'app-id': APP_ID,
        'runtime': PLATFORM,
        'runtime-version': RUNTIME_VERSION,
        'sdk': SDK,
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
                    f'install -Dm644 {metadata.name} /app/share/metainfo/{metadata.name}',
                    f'install -Dm644 payload/data/icons/sidravia.png /app/share/icons/hicolor/256x256/apps/{APP_ID}.png',
                ],
                'sources': [
                    {'type': 'dir', 'path': 'payload', 'dest': 'payload'},
                    {'type': 'file', 'path': launcher.name},
                    {'type': 'file', 'path': desktop.name},
                    {'type': 'file', 'path': metadata.name},
                ],
            },
        ],
    }
    manifest = output / f'{APP_ID}.json'
    manifest.write_text(json.dumps(descriptor, indent=2) + '\n')
    return manifest


def check_build_tools(builder: str) -> None:
    if subprocess.check_output([builder, '--version'], text=True).strip() != BUILDER_VERSION:
        raise ValueError(f'expected {BUILDER_VERSION}')
    for runtime, expected in ((PLATFORM, PLATFORM_COMMIT), (SDK, SDK_COMMIT)):
        commit = subprocess.check_output(
            ['flatpak', 'info', '--show-commit', f'{runtime}/{ARCH}/{RUNTIME_VERSION}'],
            text=True,
        ).strip()
        if commit != expected:
            raise ValueError(f'{runtime} does not match pinned commit {expected}')


def build(args: argparse.Namespace) -> Path:
    if not re.fullmatch(r'[A-Za-z0-9_.-]+', args.branch):
        raise ValueError('invalid Flatpak branch')
    receipt_sha = verify_input(args)
    check_build_tools(args.builder)
    output = args.output.resolve()
    manifest = prepare(args.archive.resolve(), args.archive_sha256, output)
    build_directory = output / 'app-build'
    repo = output / 'repo'
    state_dir = args.state_directory.resolve() if args.state_directory else output / 'builder-state'
    epoch = subprocess.check_output(
        ['git', 'show', '-s', '--format=%ct', args.build_id], cwd=REPO, text=True,
    ).strip()
    env = dict(os.environ, SOURCE_DATE_EPOCH=epoch, LC_ALL='C')
    with (output / 'build.log').open('w') as log:
        subprocess.run(
            [args.builder, '--user', '--disable-rofiles-fuse', f'--arch={ARCH}',
             f'--default-branch={args.branch}', f'--override-source-date-epoch={epoch}',
             f'--state-dir={state_dir}', f'--repo={repo}', build_directory, manifest],
            cwd=output, env=env, stdout=log, stderr=subprocess.STDOUT, check=True,
        )
    resolved_manifest = build_directory / 'files/manifest.json'
    resolved = json.loads(resolved_manifest.read_text())
    if (resolved.get('runtime-commit'), resolved.get('sdk-commit'), resolved.get('source-date-epoch')) != (
        PLATFORM_COMMIT, SDK_COMMIT, int(epoch)
    ):
        raise ValueError('built Flatpak manifest does not match pinned runtime inputs')
    payload = output / 'payload'
    product = build_directory / 'files/lib/sidravia'
    before = {path.relative_to(payload): sha256(path) for path in payload.rglob('*') if path.is_file()}
    after = {path.relative_to(product): sha256(path) for path in product.rglob('*') if path.is_file()}
    if before != after:
        raise ValueError('Flatpak changed staged product files')
    if git_identity() != args.build_id:
        raise ValueError('source checkout changed during build')

    ref = f'app/{APP_ID}/{ARCH}/{args.branch}'
    refs = subprocess.check_output(['flatpak', 'repo', '--branches', repo], text=True, env=env)
    if f'appstream2/{ARCH}' not in {line.split()[0] for line in refs.splitlines() if line.strip()}:
        raise ValueError('missing AppStream repository metadata')
    commits = subprocess.check_output(['flatpak', 'repo', f'--commits={ref}', repo], text=True, env=env)
    commit = re.search(r'^Commit:\s+([0-9a-f]{64})$', commits, re.MULTILINE)
    if not commit:
        raise ValueError('missing Flatpak application commit')
    bundle = output / f'sidravia-v{args.version}-{args.target}.flatpak'
    subprocess.run(
        ['flatpak', 'build-bundle', f'--arch={ARCH}', f'--runtime-repo={RUNTIME_REPO}',
         repo, bundle, APP_ID, args.branch],
        check=True, env=env,
    )
    report = {
        'version': args.version,
        'buildId': args.build_id,
        'target': args.target,
        'inputArchiveSHA256': args.archive_sha256,
        'producerReceiptSHA256': receipt_sha,
        'runtimeRepo': RUNTIME_REPO,
        'platformCommit': PLATFORM_COMMIT,
        'sdkCommit': SDK_COMMIT,
        'sharedModulesCommit': SHARED_MODULES,
        'resolvedManifestSHA256': sha256(resolved_manifest),
        'sourceDateEpoch': int(epoch),
        'builder': BUILDER_VERSION,
        'applicationRef': ref,
        'applicationCommit': commit.group(1),
        'bundleSHA256': sha256(bundle),
    }
    (output / 'receipt.json').write_text(json.dumps(report, indent=2) + '\n')
    return bundle


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('archive', type=Path)
    parser.add_argument('receipt', type=Path)
    parser.add_argument('output', type=Path)
    parser.add_argument('--version', required=True)
    parser.add_argument('--build-id', required=True)
    parser.add_argument('--target', required=True, choices=[TARGET])
    parser.add_argument('--archive-sha256', required=True)
    parser.add_argument('--gui-directory', required=True, type=Path)
    parser.add_argument('--go', default='go')
    parser.add_argument('--builder', default='flatpak-builder')
    parser.add_argument('--branch', default='alpha')
    parser.add_argument('--state-directory', type=Path)
    print(build(parser.parse_args()))


if __name__ == '__main__':
    main()
