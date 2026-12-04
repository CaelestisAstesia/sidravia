"""Run the original ARM64 GUI portable product through the shared private display."""
from pathlib import Path
import json
import platform
import stat
import sys
import tarfile
import tempfile

from check import (ACCOUNT, BUILD, HOME, VERSION, check_desktop, command, require, sha256,
                   verify_guest_isolation)
from verify_distribution import matches_elf, validate_product_ownership

ROOT_NAME = 'sidravia-v0.7.0-alpha.1-linux-arm64'
ARCHIVE_NAME = ROOT_NAME + '-gui-portable.tar.xz'
ARCHIVE_SHA = '0654ed7456890a378aedc58c6e803971d0ec6aea6c0115c2150c33ee64cbe9a1'
PRODUCER_SHA = '88aab2874fb30790298ada453cf603b3ec0eb80187725de9dda5cdd065e90f3d'
FIXTURES = Path('/fixture')
EVIDENCE = Path('/evidence')


def verify_input(directory):
    archive = directory / ARCHIVE_NAME
    producer = directory / 'verification.json'
    require(sha256(archive) == ARCHIVE_SHA and sha256(producer) == PRODUCER_SHA,
            'portable_archive_or_producer_sha256_mismatch')
    proof = json.loads(producer.read_bytes())
    require((proof['version'], proof['buildId'], proof['target'], proof['payloadKind'],
             proof['artifactHashes'][ARCHIVE_NAME], proof['productOwnership'], proof['sourceContents']) ==
            (VERSION, BUILD, 'linux-arm64', 'gui', ARCHIVE_SHA, 'passed', 'passed'), 'portable_producer_identity_mismatch')
    return archive, proof


def unpack(archive, proof, directory):
    with tarfile.open(archive, 'r:xz') as tar:
        tar.extractall(directory, filter='data')
    root = directory / ROOT_NAME
    require(list(directory.iterdir()) == [root], 'unexpected_portable_top_level')
    require((root / 'sidravia.layout').read_bytes() == b'sidravia-layout-v1 portable gui\n',
            'portable_gui_layout_marker_mismatch')
    manifest = root / 'sidravia-files.json'
    require(sha256(manifest) == proof['productOwnershipSha256'], 'portable_ownership_index_mismatch')
    document = json.loads(manifest.read_bytes())
    validate_product_ownership(document)
    require((document['buildId'], document['version'], document['os'], document['arch'], document['payloadKind']) ==
            (BUILD, VERSION, 'linux', 'arm64', 'gui'), 'portable_owned_files_identity_mismatch')
    files = {item['path']: item for item in document['files']}
    require({path.relative_to(root).as_posix() for path in root.rglob('*') if path.is_file()} ==
            set(files) | {'sidravia-files.json'}, 'portable_file_inventory_mismatch')
    for name, item in files.items():
        path = root / name
        require((path.stat().st_size, sha256(path), stat.S_IMODE(path.stat().st_mode)) ==
                (item['size'], item['sha256'], item['mode']), f'portable_owned_file_mismatch:{name}')
    binaries = ('sidravia_gui', 'sidraviactl', 'sidraviad')
    for binary in binaries:
        with (root / binary).open('rb') as executable:
            require(matches_elf(executable.read(24), 'arm64'), f'portable_executable_is_not_native_arm64:{binary}')
    return root, len(files) + 1


def run_portable():
    archive, producer = verify_input(FIXTURES)
    with tempfile.TemporaryDirectory(dir=HOME, prefix='stock-portable-') as working:
        directory = Path(working)
        root, file_count = unpack(archive, producer, directory)
        result = check_desktop('portable', portable_root=root)
    require(not directory.exists(), 'portable_extraction_directory_not_removed')
    return {'archiveName': ARCHIVE_NAME, 'archiveSha256': ARCHIVE_SHA, 'producerSha256': PRODUCER_SHA,
            'verifiedOwnedFiles': file_count, 'native': result, 'portableDirectoryRemoved': True}


def main(host_pid, host_net, result):
    result['isolation'] = verify_guest_isolation('arm64', host_pid, host_net)
    command('useradd', '-m', 'packagegui')
    try:
        output = command(*ACCOUNT, 'dbus-run-session', '--config-file=/fixture/bus.conf', '--',
                         'python3', '/fixture/check-portable.py', 'desktop', timeout=150).stdout
        result.update(json.loads(output))
    finally:
        for label in ('xvfb', 'openbox', 'gui'):
            log = HOME / (label + '.log')
            if log.is_file():
                (EVIDENCE / log.name).write_bytes(log.read_bytes()[-16000:])


if __name__ == '__main__':
    if sys.argv[1] == 'desktop':
        print(json.dumps(run_portable()))
    else:
        result = {'status': 'failed', 'architecture': platform.machine(), 'version': VERSION, 'buildId': BUILD}
        try:
            main(*sys.argv[1:], result)
            result['status'] = 'passed'
        except Exception as exc:
            result['reason'] = str(exc)
            raise
        finally:
            (EVIDENCE / 'report.json').write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')
