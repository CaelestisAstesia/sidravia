"""Build an offline update source while preserving the original target MSI."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

REPO = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(REPO / 'tools/developer'))
from verify_distribution import matches_pe, require, validate_product_ownership


ROLES = ('sidraviactl', 'sidraviaupdater')


def sha(path):
    with path.open('rb') as file:
        return hashlib.file_digest(file, 'sha256').hexdigest()


def put(path, data):
    path.write_text(json.dumps(data, separators=(',', ':')) + '\n', encoding='utf-8')


def replace_once(text, previous, replacement):
    require(text.count(previous) == 1, 'update_fixture_overlay_template_changed')
    return text.replace(previous, replacement, 1)


def overlay(work, public, source_tree):
    """Reuse the Go test fixture's fixed-URL transport in these test-only builds."""
    trust = source_tree / 'internal/release/trust.go'
    github = source_tree / 'internal/update/internal/github/github.go'
    template = source_tree / 'internal/update/internal/testfixture/overlay_windows.go'
    transport = template.read_text().split('s + fmt.Sprintf(`', 1)[1].split('`, strconv.Quote(source))', 1)[0]
    transport = replace_once(transport, 'var file string',
                             'root := os.Getenv("SIDRAVIA_MSI_FIXTURE_FEED")\n var file string')
    transport = replace_once(transport, 'data,e:=os.ReadFile(filepath.Join(%s,file))',
                             'if !filepath.IsAbs(root){return nil,release.ErrMetadata}\n '
                             'data,e:=os.ReadFile(filepath.Join(root,file))')
    additions = replace_once(github.read_text(), '"context"', '"context"\n"os"\n"bytes"\n"path/filepath"')
    original_key = 'NewPublisherKeys([]ed25519.PublicKey{ed25519.PublicKey(publisherPublicKey)})'
    fixture_key = 'NewPublisherKeys([]ed25519.PublicKey{{' + ','.join(map(str, public)) + '}})'
    replacements = {'Replace': {str(trust): str(work / 'trust.go'), str(github): str(work / 'github.go')}}
    (work / 'trust.go').write_text(replace_once(trust.read_text(), original_key, fixture_key), encoding='utf-8')
    (work / 'github.go').write_text(additions + transport, encoding='utf-8')
    destination = work / 'overlay.json'
    put(destination, replacements)
    return destination


def target_feed(output, args, private, public):
    receipt = json.loads(args.target_receipt.read_bytes())
    target = args.target_msi
    version = receipt['version']
    require((receipt['schemaVersion'], receipt['target'], receipt['buildId'], receipt['name'],
             receipt['size'], receipt['sha256']) ==
            (1, 'windows-' + args.arch, args.target_build_id, target.name, target.stat().st_size,
             args.target_sha256) and sha(target) == args.target_sha256, 'target_stock_msi_identity_mismatch')
    feed = output / 'feed'
    assets = feed / version
    assets.mkdir(parents=True)
    shutil.copyfile(target, assets / target.name)
    manifest = assets / 'sidravia-release-msi.json'
    put(manifest, dict(schemaVersion=2, keyId=hashlib.sha256(public.read_bytes()[-32:]).hexdigest(),
                       version=version, buildId=args.target_build_id, minimumProtocol=1,
                       assets=[dict(os='windows', arch=args.arch, kind='msi', name=target.name,
                                    size=receipt['size'], sha256=receipt['sha256'],
                                    filesSha256=receipt['filesSha256'], payloadKind='gui')]))
    signature = assets / 'sidravia-release-msi.sig'
    subprocess.run(['openssl', 'pkeyutl', '-sign', '-rawin', '-keyform', 'DER',
                    '-inkey', private, '-in', manifest, '-out', signature], check=True)
    subprocess.run(['openssl', 'pkeyutl', '-verify', '-rawin', '-pubin', '-keyform', 'DER',
                    '-inkey', public, '-in', manifest, '-sigfile', signature], check=True)
    url = f'https://github.com/CaelestisAstesia/sidravia/releases/download/v{version}/{target.name}'
    put(feed / 'api.json', [dict(id=1, tag_name='v'+version, prerelease='-' in version,
                               assets=[dict(id=1, name=target.name, size=receipt['size'], state='uploaded',
                                            digest='sha256:'+receipt['sha256'], browser_download_url=url)])])
    shutil.copyfile(args.target_receipt, output / 'target-receipt.json')
    return receipt


def source_msi(work, output, args, public):
    source = work / 'msi-input'
    shutil.copytree(args.source_input, source)
    payload = source / 'payload'
    index = payload / 'sidravia-files.json'
    descriptor = json.loads((source / 'installer.json').read_bytes())
    version = descriptor['version']
    ownership = json.loads(index.read_bytes())
    validate_product_ownership(ownership)
    require(sha(index) == args.source_stock_index_sha256 and
            (ownership['version'], ownership['buildId'], ownership['os'], ownership['arch'],
             ownership['payloadKind'], descriptor['target']) ==
            (version, args.source_build_id, 'windows', args.arch, 'gui', 'windows-'+args.arch),
            'source_stock_msi_input_identity_mismatch')
    files = {row['path']: row for row in ownership['files']}
    require(set(files) == {file.relative_to(payload).as_posix() for file in payload.rglob('*')
                          if file.is_file() and file != index}, 'source_stock_msi_inventory_mismatch')
    for name, row in files.items():
        file = payload / name
        require((file.stat().st_size, sha(file)) == (row['size'], row['sha256']), 'source_stock_file_mismatch:'+name)
    build_overlay = overlay(work, public, args.source_tree)
    replaced = {}
    for role in ROLES:
        name = role + '.exe'
        file = payload / name
        row = files[name]
        subprocess.run([args.go, 'build', '-mod=readonly', '-trimpath', '-buildvcs=false',
                        '-overlay', build_overlay,
                        '-ldflags', f'-X main.ProductVersion={version} -X main.BuildID={args.source_build_id}',
                        '-o', file, './cmd/'+role], cwd=args.source_tree,
                       env=dict(os.environ, GOOS='windows', GOARCH=args.arch, CGO_ENABLED='0', GOTOOLCHAIN='local'),
                       check=True)
        require(matches_pe(file.read_bytes(), args.arch), 'fixture_executable_architecture_mismatch')
        replaced[name] = {'stockSha256': row['sha256'], 'fixtureSha256': sha(file)}
        require(replaced[name]['stockSha256'] != replaced[name]['fixtureSha256'], 'source_fixture_overlay_was_not_applied')
        row.update(size=file.stat().st_size, sha256=replaced[name]['fixtureSha256'])
    put(index, ownership)
    name = f'sidravia-v{version}-windows-{args.arch}-setup.msi'
    package = output / name
    receipt = output / (name + '.json')
    tools = args.msi_tools / 'build/tools'
    subprocess.run([sys.executable, args.source_tree / 'packaging/windows/msi/build.py', '--wixl', tools / 'wixl/wixl',
                    '--msiinfo', tools / 'msiinfo', '--msibuild', tools / 'msibuild',
                    '--msiextract', tools / 'msiextract', '--wixl-extensions', args.msi_tools / 'source/data/ext',
                    '--input', source, '--output', package, '--receipt', receipt,
                    '--build-id', args.source_build_id], check=True)
    summary = subprocess.check_output([tools / 'msiinfo', 'suminfo', package], text=True)
    template = {'amd64': 'x64;1033', 'arm64': 'Arm64;1033'}[args.arch]
    require(f'Template: {template}' in summary, 'source_fixture_msi_architecture_mismatch')
    producer = json.loads(receipt.read_bytes())
    require(producer['filesSha256'] == sha(index) and producer['sha256'] == sha(package), 'source_fixture_receipt_mismatch')
    return producer, replaced


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for option in ('source-tree', 'source-input', 'target-msi', 'target-receipt', 'msi-tools', 'output'):
        parser.add_argument('--'+option, required=True, type=lambda value: Path(value).resolve())
    for option in ('source-build-id', 'target-build-id', 'source-stock-index-sha256', 'target-sha256'):
        parser.add_argument('--'+option, required=True)
    parser.add_argument('--go', default='go')
    parser.add_argument('--arch', choices=('amd64', 'arm64'), required=True)
    args = parser.parse_args()
    require(not args.output.exists(), 'fixture_output_already_exists')
    revision = subprocess.check_output(['git', 'rev-parse', '--verify', 'HEAD'],
                                       cwd=args.source_tree, text=True).strip()
    require(revision == args.source_build_id, 'source_fixture_checkout_identity_mismatch')
    subprocess.run(['git', 'diff', '--exit-code', revision, '--', '.'], cwd=args.source_tree, check=True)
    with tempfile.TemporaryDirectory(prefix='sidravia-msi-fixture-') as folder:
        work = Path(folder)
        private = work / 'synthetic.der'
        public = work / 'public.der'
        subprocess.run(['openssl', 'genpkey', '-algorithm', 'ED25519', '-outform', 'DER', '-out', private], check=True)
        private.chmod(0o600)
        subprocess.run(['openssl', 'pkey', '-in', private, '-inform', 'DER', '-pubout', '-outform', 'DER',
                        '-out', public], check=True)
        output = work / 'artifact'
        target = target_feed(output, args, private, public)
        private.unlink()
        source, replaced = source_msi(work, output, args, public.read_bytes()[-32:])
        require(tuple(map(int, source['productVersion'].split('.'))) < tuple(map(int, target['productVersion'].split('.')))
                and source['version'] != target['version'], 'versions_do_not_form_forward_update')
        put(output / 'fixture.json', dict(schemaVersion=1, fixtureOnly=True, source=source, target=target,
                                          sourceStockIndexSha256=args.source_stock_index_sha256, replaced=replaced))
        shutil.copytree(output, args.output)


if __name__ == '__main__':
    main()
