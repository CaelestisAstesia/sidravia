"""Run the original ARM64 GUI portable product through the shared private display."""
from pathlib import Path
import json
import platform
import stat
import sys
import tarfile
import tempfile

from check import (ACCOUNT, BUILD, HOME, VERSION, check_desktop, command, require, sha256,
                   private_display, verify_guest_isolation)
from verify_distribution import matches_elf, validate_product_ownership

ROOT_NAME = 'sidravia-v0.7.0-alpha.1-linux-arm64'
ARCHIVE_NAME = ROOT_NAME + '-gui-portable.tar.gz'
ARCHIVE_SHA = 'a040b727a8fbae2613eafc6b8742180415cfe6d449e13650959aab836f73528f'
PRODUCER_SHA = 'fc3c57eb2d8c38332d91613df1f6adb14caf05e6baba2e44b2836b4622161426'
FIXTURES = Path('/fixture')
EVIDENCE = Path('/evidence')
BUSINESS_OUTPUT = HOME / 'business'
BUSINESS_WORKER = FIXTURES / 'linux_stock_portable_business.py'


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
    with tarfile.open(archive, 'r:gz') as tar:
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


def run_business(root):
    BUSINESS_OUTPUT.mkdir(mode=0o700)
    with private_display() as env:
        command(sys.executable, '-B', str(BUSINESS_WORKER), '--inside', str(root), str(BUSINESS_OUTPUT),
                ARCHIVE_SHA, BUILD, VERSION, timeout=75, env=env)
    result = json.loads((BUSINESS_OUTPUT / 'business.json').read_bytes())
    stage_ids = {row['stage'] for row in result['stages']}
    counts = result['finalPackets']
    expected_stages = {'private-accessibility-bus', 'stock-desktop-runtime-ready', 'saved-without-starting',
                       'authenticated-with-business-and-owned-socket', 'suspended-with-socket-released',
                       'stock-desktop-owner-and-daemon-exited', 'synthetic-peer-port-released'}
    require(result['status'] == 'passed' and result['archiveSHA256'] == ARCHIVE_SHA
            and result['buildId'] == BUILD and stage_ids >= expected_stages
            and counts['login'] == 1 and counts['keepalive'] >= 2 and counts['logout'] == 1,
            'portable_business_observation_incomplete')
    return result


def run_portable(*, business=False):
    archive, producer = verify_input(FIXTURES)
    with tempfile.TemporaryDirectory(dir=HOME, prefix='stock-portable-') as working:
        directory = Path(working)
        root, file_count = unpack(archive, producer, directory)
        try:
            result = run_business(root) if business else check_desktop('portable', portable_root=root)
        finally:
            if not business:
                logs = sorted((root / 'logs').glob('*.log'))
                with (HOME / 'portable-product.log').open('wb') as capture:
                    for log in logs:
                        capture.write(log.name.encode() + b'\n')
                        capture.write(log.read_bytes()[-8000:])
    require(not directory.exists(), 'portable_extraction_directory_not_removed')
    return {'archiveName': ARCHIVE_NAME, 'archiveSha256': ARCHIVE_SHA, 'producerSha256': PRODUCER_SHA,
            'verifiedOwnedFiles': file_count, 'business' if business else 'native': result,
            'portableDirectoryRemoved': True}


def main(host_pid, host_net, result, *, business=False):
    result['isolation'] = verify_guest_isolation('arm64', host_pid, host_net)
    command('useradd', '-m', 'packagegui')
    try:
        output = command(*ACCOUNT, 'dbus-run-session', '--config-file=/fixture/bus.conf', '--',
                         'python3', '/fixture/check-portable.py', 'business' if business else 'desktop', timeout=150).stdout
        result.update(json.loads(output))
    finally:
        for label in ('xvfb', 'openbox', 'gui', 'portable-product'):
            log = HOME / (label + '.log')
            if log.is_file():
                (EVIDENCE / log.name).write_bytes(log.read_bytes()[-16000:])
        if business:
            for name in ('business.json', 'gui.log', 'atspi.log', 'registry.log'):
                log = BUSINESS_OUTPUT / name
                if log.is_file():
                    (EVIDENCE / name).write_bytes(log.read_bytes()[-16000:])


if __name__ == '__main__':
    if sys.argv[1] in ('desktop', 'business'):
        print(json.dumps(run_portable(business=sys.argv[1] == 'business')))
    else:
        result = {'status': 'failed', 'architecture': platform.machine(), 'version': VERSION, 'buildId': BUILD}
        try:
            host_pid, host_net, *mode = sys.argv[1:]
            require(mode in ([], ['--business']), 'unsupported_arm64_portable_lane')
            if mode:
                result['businessWorkerSha256'] = sha256(BUSINESS_WORKER)
            main(host_pid, host_net, result, business=bool(mode))
            result['status'] = 'passed'
        except Exception as exc:
            result['reason'] = str(exc)
            raise
        finally:
            (EVIDENCE / 'report.json').write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')
