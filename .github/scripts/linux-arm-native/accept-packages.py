"""Bind the shared Linux package scenarios to this exact ARM64 release input."""
from pathlib import Path
from types import SimpleNamespace
import argparse
import json
import platform
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / 'tools' / 'developer'))

import functional_linux_packages as packages

BUILD = '95653c2e0b0d2549ff71cae18ee1998705825811'
VERSION = '0.7.0-alpha.1'
LEGACY = {'version': '0.6.0-alpha.1', 'buildId': '3f50b0ee653c921454d890f70cd9dd058ac826d5'}
OLD_SHA = '250f404665ba14ce51df8d64105c10e6a0381c0e8a410546f0c1fe05039b884c'
REVISION = {
    'rpm': ('sidravia-core-0.7.0~alpha.1-1.aarch64.rpm', 'aarch64',
            '4722ca9aa8cdef9682800677579c3e7bac35b65f61c2a4cafd10b290cc7af5cf',
            'd17579ea908b6aa28fb970d2541eacd4c551c71741d287bf92aa2b8c7c691c21'),
    'deb': ('sidravia-core_0.7.0~alpha.1-1_arm64.deb', 'arm64',
            'd504d8249e6c5bbf1511a4a35274431e70d2bb08a02c76b1eff33bfeeac1bf37',
            'f3f3d9a5588d39e419870af01f1bc61a9a3ff91e5fb1eacb0f52766665be86f7'),
}


def candidate(directory, flavor):
    name, arch, expected, producer_hash = REVISION[flavor]
    package = directory / 'core' / name
    producer = package.with_name(name + '.json')
    packages.require(packages.sha256(package) == expected, 'candidate_package_sha256_mismatch')
    packages.require(packages.sha256(producer) == producer_hash, 'candidate_producer_sha256_mismatch')
    report = json.loads(producer.read_bytes())
    packages.require(
        (report['package'], report['architecture'], report['sha256'], report['kind'], report['version'],
         report['source']['commit'], report['source']['dirty'], report['source_unchanged']) ==
        (name, arch, expected, 'core', VERSION, BUILD, False, True),
        'candidate_producer_identity_mismatch',
    )
    return package, expected, producer_hash


def scenario_list(family):
    if family == 'dnf':
        actions = ('dnf.install', 'dnf.upgrade', 'dnf.remove')
    else:
        actions = packages.MANAGERS[family]
    return [f'cli.{action}/{branch}' for action in actions for branch in ('normal', 'rejected-or-unavailable')]


def lane(family, args, expected, image_id):
    scenarios = scenario_list(family)
    observed, fallback = packages.run(ROOT, args, family, scenarios)
    rows = {}
    for name in scenarios:
        row = observed.get(name, fallback)
        if row['status'] == 'passed':
            version = LEGACY if name == 'cli.dnf.install/normal' else {'version': VERSION, 'buildId': BUILD}
            if (row.get('artifactSha256') != expected or row.get('imageArchitecture') != 'arm64'
                    or row.get('imageId', '').removeprefix('sha256:') != image_id
                    or row.get('cleanup') != 'passed' or row.get('isolatedNetwork') is not True
                    or row.get('localRootlessEngineVerified') is not True
                    or (row.get('installedCtlObserved') is True and row.get('installedCtlIdentity') != version)):
                row = {**row, 'status': 'failed', 'reason': 'native_scenario_provenance_mismatch'}
        rows[name] = row
    if all(row['status'] == 'passed' for row in rows.values()):
        state = 'passed'
    elif any(row['status'] == 'failed' for row in rows.values()):
        state = 'failed'
    else:
        state = 'blocked'
    return {'status': state, 'imageId': image_id, 'cleanup': fallback.get('cleanup'), 'cases': rows}


def exercise(options, result):
    packages.require(platform.system() == 'Linux' and platform.machine() == 'aarch64',
                     'native_linux_arm64_required')
    image_info = subprocess.check_output(
        ['podman', 'image', 'inspect', '--format', '{{.Id}} {{.Architecture}}', '--', options.image],
        text=True, timeout=10).split()
    image_id, architecture = image_info
    image_id = image_id.removeprefix('sha256:')
    packages.require(len(image_id) == 64 and architecture == 'arm64', 'native_arm64_image_required')
    path, digest, producer = candidate(options.candidate, options.kind)
    result['candidate'] = {'version': VERSION, 'buildId': BUILD, 'package': path.name, 'sha256': digest,
                           'producerSha256': producer}
    common = {'output': options.output, 'native_architecture': 'arm64'}
    if options.kind == 'deb':
        apt = SimpleNamespace(**common, debian_image=image_id, deb_package=path)
        result['lanes']['linux-arm64-core-deb'] = lane('apt', apt, {'candidate.deb': digest}, image_id)
        return
    packages.require(options.legacy_rpm is not None and packages.sha256(options.legacy_rpm) == OLD_SHA,
                     'published_legacy_rpm_sha256_mismatch')
    result['upgradeSource'] = {**LEGACY, 'package': options.legacy_rpm.name, 'sha256': OLD_SHA}
    params = SimpleNamespace(**common, fedora_image=image_id, rpm_old=options.legacy_rpm, rpm_new=path,
                             package_flow='legacy-upgrade')
    result['lanes']['linux-arm64-core-rpm'] = lane('dnf', params, {'old.rpm': OLD_SHA, 'new.rpm': digest}, image_id)
    result['lanes']['linux-arm64-systemd-user'] = lane('systemd', params, {'new.rpm': digest}, image_id)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('kind', choices=REVISION)
    parser.add_argument('--candidate', type=Path, required=True)
    parser.add_argument('--legacy-rpm', type=Path)
    parser.add_argument('--image', required=True)
    parser.add_argument('--output', type=Path, required=True)
    options = parser.parse_args()
    options.output = options.output.resolve()
    options.output.mkdir()
    result = {'schemaVersion': 1, 'kind': 'hosted-linux-arm64-core-acceptance', 'status': 'failed',
              'hostArchitecture': platform.machine(), 'scenariosSha256': packages.sha256(Path(packages.__file__)),
              'lanes': {}}
    try:
        exercise(options, result)
        result['status'] = ('passed' if all(row['status'] == 'passed' for row in result['lanes'].values()) else
                            'failed' if any(row['status'] == 'failed' for row in result['lanes'].values()) else 'blocked')
    except Exception as error:
        result['reason'] = str(error) if isinstance(error, packages.PackageCheck) else type(error).__name__
        raise
    finally:
        (options.output / 'report.json').write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')
    return {'passed': 0, 'failed': 1, 'blocked': 3}[result['status']]


if __name__ == '__main__':
    raise SystemExit(main())
