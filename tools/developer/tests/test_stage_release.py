import base64
import hashlib
import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from release_artifacts import MSI_MANIFEST, request_document
from stage_release import stage


class StageReleaseTests(unittest.TestCase):
    version = '0.6.0-alpha.1'
    commit = 'a' * 40

    def setUp(self):
        sandbox = tempfile.TemporaryDirectory()
        self.addCleanup(sandbox.cleanup)
        self.root = Path(sandbox.name)
        self.expected_payloads = set()
        self.publisher_key = self.root / 'trusted-public-key'
        self.publisher_key.write_bytes(base64.b64encode(bytes(range(32))))
        for arch in ('amd64', 'arm64'):
            windows = f'windows-{arch}'
            linux = f'linux-{arch}'
            self.installer(windows)
            self.installer(windows, system=True)
            for kind in ('gui', 'core'):
                self.distribution(windows, kind, 'zip')
                self.distribution(linux, kind, 'xz')
                for extension in ('rpm', 'deb'):
                    self.system_package(linux, arch, kind, extension)

    def write_package(self, path, *, public_name=None):
        self.expected_payloads.add(public_name or path.name)
        path.write_bytes(path.name.encode('ascii'))
        return hashlib.sha256(path.read_bytes()).hexdigest()

    def distribution(self, target, kind, encoding):
        base = f'sidravia-v{self.version}-{target}'
        lane = self.root / 'inputs' / (base if encoding == 'zip' else base + '-portable')
        group = lane / kind
        group.mkdir(parents=True)
        extension = 'zip' if encoding == 'zip' else 'tar.xz'
        name = f'{base}-{kind}-portable.{extension}'
        if kind == 'gui':
            (lane / 'gui-input').mkdir(exist_ok=True)
        hashes = {name: self.write_package(group / name)}
        (group / 'SHA256SUMS.txt').write_text(f'{hashes[name]}  {name}\n')
        receipt = 'verification.json' if encoding == 'zip' and kind == 'gui' else kind + '-verification.json'
        (lane / receipt).write_text(json.dumps(dict(
            version=self.version, buildId=self.commit, target=target, payloadKind=kind,
            artifactHashes=hashes, productOwnershipSha256='1' * 64)))

    def system_package(self, target, arch, kind, extension):
        base = f'sidravia-v{self.version}-{target}'
        group = self.root / 'inputs' / f'{base}-{extension}' / kind
        group.mkdir(parents=True)
        architecture = {'amd64': 'x86_64', 'arm64': 'aarch64'}[arch] if extension == 'rpm' else arch
        product = 'sidravia' if kind == 'gui' else 'sidravia-core'
        package_version = self.version.replace('-alpha.', '~alpha.')
        if extension == 'rpm':
            name = f'{product}-{package_version}-1.{architecture}.rpm'
            public_name = f'{product}-{self.version}-1.{architecture}.rpm'
        else:
            name = f'{product}_{package_version}-1_{architecture}.deb'
            public_name = f'{product}_{self.version}-1_{architecture}.deb'
        proof = json.loads((self.root / 'inputs' / (base + '-portable') / (kind + '-verification.json')).read_text())
        if extension == 'deb':
            proof['artifactHashes'][f'{base}-{kind}-portable.tar.xz'] = 'a' * 64
            (group / 'portable-verification.json').write_text(json.dumps(proof))
        receipt = dict(portableSHA256=next(iter(proof['artifactHashes'].values())), version=self.version, source=dict(commit=self.commit, dirty=False),
                       source_unchanged=True, architecture=architecture, kind=kind, package=name,
                       sha256=self.write_package(group / name, public_name=public_name))
        (group / (name + '.json')).write_text(json.dumps(receipt))

    def test_assembles_xz_only_assets_and_valid_request_paths(self):
        with patch('stage_release.public_check') as inspect:
            self.assertEqual(stage(self.root, self.version, self.commit, publisher_key=self.publisher_key), 20)
        args = inspect.call_args.args
        self.assertEqual(args[2], 'inspect')
        self.assertEqual(args[3], (self.root / 'requests' / MSI_MANIFEST).read_bytes())
        installer_manifest = json.loads(args[3])
        self.assertEqual(installer_manifest['keyId'], hashlib.sha256(bytes(range(32))).hexdigest())
        self.assertEqual([asset['arch'] for asset in installer_manifest['assets']], ['amd64', 'arm64'])
        for arch in ('amd64', 'arm64'):
            system = f'sidravia-v{self.version}-windows-{arch}-system-setup.msi'
            self.assertTrue((self.root / 'assets' / system).is_file())
            self.assertNotIn(system, [asset['name'] for asset in installer_manifest['assets']])
        for asset in installer_manifest['assets']:
            package = self.root / 'assets' / asset['name']
            self.assertEqual((asset['kind'], asset['sha256'], asset['size']),
                             ('msi', hashlib.sha256(package.read_bytes()).hexdigest(), package.stat().st_size))
        published = {p.name for p in (self.root / 'assets').iterdir()}
        self.assertEqual(published, self.expected_payloads | {'SHA256SUMS.txt'})
        listed = (self.root / 'assets/SHA256SUMS.txt').read_text().splitlines()
        self.assertEqual(len(listed), 20)
        self.assertEqual({line.split('  ')[1] for line in listed}, self.expected_payloads)
        for line in listed:
            digest, name = line.split('  ')
            self.assertEqual(hashlib.sha256((self.root / 'assets' / name).read_bytes()).hexdigest(), digest)
        for source in (self.root / 'inputs').glob('*/*/*~*'):
            if source.suffix in {'.rpm', '.deb'}:
                alias = self.root / 'assets' / source.name.replace('~', '-')
                self.assertEqual(alias.read_bytes(), source.read_bytes())
        for manifest, asset_count in (('sidravia-release', 3), ('sidravia-release-extended', 2),
                                      ('sidravia-release-xz', 3)):
            path = self.root / 'requests' / f'{manifest}.request.json'
            request = request_document(path)
            self.assertFalse(any(name.endswith('.tar.gz') for name in request['expectedAssets']))
            groups = request['distributions']
            self.assertEqual(len(request['expectedAssets']), asset_count)
            for group in groups:
                for key in ('directory', 'guiDirectory'):
                    if key in group:
                        self.assertTrue((path.parent / group[key]).is_dir())
            if manifest.endswith('extended'):
                assets = set(request['expectedAssets'])
                prefix = f'sidravia-v{self.version}-linux-arm64-gui-portable.tar.'
                self.assertIn(prefix + 'xz', assets)

    def installer(self, target, *, system=False):
        base = f'sidravia-v{self.version}-{target}'
        lane = self.root / 'inputs'
        directory = lane / (base + '-system') if system else lane / base / 'msi'
        directory.mkdir(parents=True)
        name = base + ('-system-setup.msi' if system else '-setup.msi')
        package = directory / name
        sha = self.write_package(package)
        receipt = dict(schemaVersion=1, version=self.version, buildId=self.commit, target=target,
                       productVersion='0.6.2', name=name, sha256=sha, size=package.stat().st_size,
                       filesSha256='2' * 64)
        (directory / (name + '.json')).write_text(json.dumps(receipt))

    def test_system_msi_must_match_user_payload_and_be_distinct(self):
        directory, = (self.root / 'inputs').glob('*windows-amd64-system')
        receipt, = directory.glob('*.msi.json')
        original = json.loads(receipt.read_text())
        for field, value in [('filesSha256', '3' * 64), ('productVersion', '0.6.3')]:
            with self.subTest(field=field):
                receipt.write_text(json.dumps({**original, field: value}))
                self.assert_rejected_pair()
        user, = (self.root / 'inputs').glob('*windows-amd64/msi/*.msi')
        content = user.read_bytes()
        (directory / original['name']).write_bytes(content)
        original.update(size=len(content), sha256=hashlib.sha256(content).hexdigest())
        receipt.write_text(json.dumps(original))
        self.assert_rejected_pair()

    def assert_rejected_pair(self):
        with patch('stage_release.public_check') as inspect:
            with self.assertRaisesRegex(ValueError, 'msi_scope_pair_mismatch'):
                stage(self.root, self.version, self.commit, publisher_key=self.publisher_key)
            inspect.assert_not_called()
        self.assertFalse((self.root / 'assets').exists())
        self.assertFalse((self.root / 'requests').exists())

    def test_msi_rejects_changed_bytes_and_publishes_no_partial_candidate(self):
        package, = (self.root / 'inputs').glob('*windows-arm64/msi/*.msi')
        package.write_bytes(b'wrong artifact')
        with patch('stage_release.public_check') as inspect:
            with self.assertRaisesRegex(ValueError, 'asset_checksum_mismatch'):
                stage(self.root, self.version, self.commit, publisher_key=self.publisher_key)
            inspect.assert_not_called()
        self.assertFalse((self.root / 'assets').exists())
        self.assertFalse((self.root / 'requests').exists())

    def test_refuses_system_package_from_another_portable_input(self):
        for extension in ('rpm', 'deb'):
            group = self.root / 'inputs' / f'sidravia-v{self.version}-linux-arm64-{extension}' / 'gui'
            proof, = group.glob('*.' + extension + '.json')
            original = proof.read_bytes()
            receipt = json.loads(original)
            receipt['portableSHA256'] = '2' * 64
            proof.write_text(json.dumps(receipt))
            with self.subTest(extension=extension), patch('stage_release.public_check'):
                with self.assertRaisesRegex(ValueError, 'portable_digest_mismatch'):
                    stage(self.root, self.version, self.commit, publisher_key=self.publisher_key)
            proof.write_bytes(original)
            self.assertFalse((self.root / 'assets').exists())

    def test_refuses_equal_but_invalid_deb_input_digests(self):
        group = self.root / 'inputs' / f'sidravia-v{self.version}-linux-amd64-deb' / 'core'
        package, = group.glob('*.deb.json')
        proof = group / 'portable-verification.json'
        receipt = json.loads(proof.read_text())
        receipt['artifactHashes'][next(iter(receipt['artifactHashes']))] = None
        proof.write_text(json.dumps(receipt))
        package.write_text(json.dumps(dict(json.loads(package.read_text()), portableSHA256=None)))
        with patch('stage_release.public_check'), self.assertRaisesRegex(ValueError, 'invalid_distribution_digest'):
            stage(self.root, self.version, self.commit, publisher_key=self.publisher_key)

    def test_refuses_archive_digest_mismatch_without_partial_candidate(self):
        lane = self.root / 'inputs' / f'sidravia-v{self.version}-linux-arm64-portable'
        receipt_path = lane / 'gui-verification.json'
        receipt = json.loads(receipt_path.read_text())
        receipt['artifactHashes'][next(iter(receipt['artifactHashes']))] = '2' * 64
        receipt_path.write_text(json.dumps(receipt))
        with patch('stage_release.public_check'):
            with self.assertRaisesRegex(ValueError, 'asset_checksum_mismatch'):
                stage(self.root, self.version, self.commit, publisher_key=self.publisher_key)
        self.assertFalse((self.root / 'assets').exists())
        self.assertFalse((self.root / 'requests').exists())
