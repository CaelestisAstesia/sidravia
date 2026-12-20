"""Assemble a release candidate from the verified Package workflow artifacts."""

import argparse
import hashlib
import json
import re
import shutil
import tempfile
from pathlib import Path

from verification_commands import product_version
from release_artifacts import (
    MSI_MANIFEST, WINDOWS_ARCHITECTURES, document, plain_path,
    public_check, public_identity_bytes, read_public, require,
)


SOURCE = Path(__file__).resolve().parents[2]


def stage(directory, version, build_id, *, publisher_key, go='go'):
    require(re.fullmatch(r'[0-9][0-9A-Za-z.+-]*', version), 'invalid_version')
    require(re.fullmatch(r'[0-9a-f]{40}', build_id), 'invalid_build_commit')
    inputs = plain_path(directory / 'inputs', directory=True)
    require(not any((directory / name).exists() for name in ('assets', 'requests')),
            'candidate_output_already_exists')
    public_data = read_public(publisher_key, 256)
    installer_manifest = dict(schemaVersion=2, keyId=public_identity_bytes(public_data),
                              version=version, buildId=build_id, minimumProtocol=1, assets=[])
    hashes = {}
    requests = {
        name: dict(schemaVersion=1, version=version, buildId=build_id,
                   expectedAssets=[], distributions=[])
        for name in ('sidravia-release', 'sidravia-release-xz', 'sidravia-release-extended')
    }

    def add_package(source, expected_hash, *, public_name=None):
        source = plain_path(source)
        name = public_name or source.name
        require(name not in hashes and source.stat().st_size > 0, f'duplicate_or_empty_asset: {name}')
        staged = assets / name
        shutil.copyfile(source, staged)
        with staged.open('rb') as handle:
            actual_hash = hashlib.file_digest(handle, 'sha256').hexdigest()
        require(actual_hash == expected_hash, f'asset_checksum_mismatch: {name}')
        hashes[name] = actual_hash

    def add_installer(path, target, name):
        msi = plain_path(path, directory=True)
        require({item.name for item in msi.iterdir()} == {name, name + '.json'}, f'msi_artifact_set: {target}')
        receipt = document(msi / (name + '.json'))
        require((receipt.get('schemaVersion'), receipt.get('version'), receipt.get('buildId'),
                 receipt.get('target'), receipt.get('name')) == (1, version, build_id, target, name),
                f'msi_identity_mismatch: {target}')
        add_package(msi / name, receipt['sha256'])
        size = (assets / name).stat().st_size
        require(isinstance(receipt.get('productVersion'), str) and receipt['productVersion']
                and type(receipt['size']) is int and size == receipt['size']
                and re.fullmatch('[0-9a-f]{64}', receipt['filesSha256']),
                f'msi_ownership_mismatch: {target}')
        return receipt

    def distribution_receipt(path, target, kind, names):
        receipt = document(path)
        require((receipt['version'], receipt['buildId'], receipt['target'], receipt['payloadKind'])
                == (version, build_id, target, kind), f'distribution_identity_mismatch: {path}')
        require(set(receipt['artifactHashes']) == set(names), f'distribution_names_mismatch: {path}')
        require(all(isinstance(value, str) and re.fullmatch('[0-9a-f]{64}', value)
                    for value in receipt['artifactHashes'].values()), f'invalid_distribution_digest: {path}')
        require(re.fullmatch(r'[0-9a-f]{64}', receipt['productOwnershipSha256']), f'invalid_ownership: {path}')
        return receipt

    def add_distribution(lane, target, kind, names, manifest):
        source = plain_path(lane / kind, directory=True)
        receipt_name = 'verification.json' if target.startswith('windows-') and kind == 'gui' else kind + '-verification.json'
        receipt = distribution_receipt(lane / receipt_name, target, kind, names)
        require({item.name for item in source.iterdir()} == set(names) | {'SHA256SUMS.txt'},
                f'distribution_files_mismatch: {source}')
        for name in names:
            add_package(source / name, receipt['artifactHashes'][name])
        request = requests[manifest]
        entry = {'directory': '../inputs/' + source.relative_to(inputs).as_posix(), 'target': target}
        if kind == 'gui':
            gui = plain_path(lane / 'gui-input', directory=True)
            entry['guiDirectory'] = '../inputs/' + gui.relative_to(inputs).as_posix()
        request['expectedAssets'].extend(names)
        request['distributions'].append(entry)
        return receipt['artifactHashes'][names[0]]

    def add_system_package(source, arch, kind, extension, portable):
        package, = source.glob('*.' + extension)
        receipt = document(package.with_name(package.name + '.json'))
        architecture = {'amd64': 'x86_64', 'arm64': 'aarch64'}[arch] if extension == 'rpm' else arch
        require((receipt['version'], receipt['source']['commit'], receipt['kind'],
                 receipt['architecture'], receipt['package'])
                == (version, build_id, kind, architecture, package.name),
                f'system_package_identity_mismatch: {package.name}')
        require(receipt['source_unchanged'] is True and receipt['source']['dirty'] is False,
                f'system_package_source_changed: {package.name}')
        name = f'sidravia-v{version}-linux-{arch}-{kind}-portable.tar.xz'
        if extension == 'deb':
            verified = distribution_receipt(source / 'portable-verification.json', f'linux-{arch}', kind, [name])
            portable = verified['artifactHashes'][name]
        require(receipt['portableSHA256'] == portable,
                f'portable_digest_mismatch: {package.name}')
        # GitHub rewrites tildes in release asset names. Use the public alias
        # when staging checksums, while validating the original producer name.
        add_package(package, receipt['sha256'], public_name=package.name.replace('~', '-'))

    with tempfile.TemporaryDirectory(prefix='.candidate-', dir=directory) as temporary:
        assets = Path(temporary) / 'assets'
        assets.mkdir()
        request_dir = Path(temporary) / 'requests'
        request_dir.mkdir()
        for arch in WINDOWS_ARCHITECTURES:
            target = f'windows-{arch}'
            base = f'sidravia-v{version}-{target}'
            lane = inputs / base
            add_distribution(lane, target, 'gui', [f'{base}-gui-portable.zip'],
                             'sidravia-release-extended' if arch == 'arm64' else 'sidravia-release')
            add_distribution(lane, target, 'core', [f'{base}-core-portable.zip'], 'sidravia-release')
            name = f'{base}-setup.msi'
            receipt = add_installer(lane / 'msi', target, name)
            system = add_installer(inputs / (base + '-system'), target, f'{base}-system-setup.msi')
            require(system['filesSha256'] == receipt['filesSha256']
                    and system['productVersion'] == receipt['productVersion']
                    and system['sha256'] != receipt['sha256'], 'msi_scope_pair_mismatch')
            installer_manifest['assets'].append(dict(os='windows', arch=arch, kind='msi', name=name, size=receipt['size'],
                                                     sha256=hashes[name], filesSha256=receipt['filesSha256'],
                                                     payloadKind='gui'))
            target = f'linux-{arch}'
            base = f'sidravia-v{version}-{target}'
            lane = inputs / (base + '-portable')
            for kind in ('gui', 'core'):
                extended = arch == 'arm64' and kind == 'gui'
                name = f'{base}-{kind}-portable.tar.xz'
                portable = add_distribution(lane, target, kind, [name],
                                            'sidravia-release-extended' if extended else 'sidravia-release-xz')
                for extension in ('rpm', 'deb'):
                    add_system_package(inputs / (base + '-' + extension) / kind, arch, kind, extension, portable)
        (assets / 'SHA256SUMS.txt').write_text(
            ''.join(f'{digest}  {name}\n' for name, digest in sorted(hashes.items())), encoding='ascii')
        for name, request in requests.items():
            (request_dir / (name + '.request.json')).write_text(
                json.dumps(request, indent=2) + '\n', encoding='utf-8')
        manifest_data = (json.dumps(installer_manifest, separators=(',', ':')) + '\n').encode()
        public_check(SOURCE, go, 'inspect', manifest_data, public_data)
        (request_dir / MSI_MANIFEST).write_bytes(manifest_data)
        assets.rename(directory / 'assets')
        request_dir.rename(directory / 'requests')
    return len(hashes)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--directory', type=Path, required=True)
    parser.add_argument('--version', help='expected product version from VERSION')
    parser.add_argument('--build-id', required=True)
    parser.add_argument('--publisher-key', type=Path, required=True,
                        help='trusted public key for offline MSI manifest preparation')
    parser.add_argument('--go', default='go')
    args = parser.parse_args()
    try:
        version = product_version(SOURCE)
        require(args.version is None or args.version == version, 'expected version does not match VERSION')
        count = stage(args.directory, version, args.build_id, publisher_key=args.publisher_key, go=args.go)
    except (OSError, ValueError, KeyError, TypeError) as error:
        parser.exit(1, f'release candidate assembly failed: {error}\n')
    print(f'Assembled {count} verified packages and three unsigned manifest requests.')
    print('Prepared the MSI manifest for offline signing.')


if __name__ == '__main__':
    main()
