"""Read inert MSI fixtures and exercise AppSearch and LaunchConditions only."""
import argparse
import ctypes
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

import windows_go_receipt as receipt


SCOPES = ('user', 'machine')
PREDECESSOR = 'SIDRAVIA_REPLACED_PRODUCTS'
MACHINE_BLOCKER = 'SIDRAVIA_MACHINE_PRODUCTS'
# (package, case) -> (visible fixture scope, injected detection property, result)
CASES = {
    ('user', 'clean'): (None, None, 0),
    ('user', 'same'): ('user', PREDECESSOR, 0),
    ('user', 'cross'): ('machine', None, 1603),
    ('user', 'cross-upgrade'): ('machine', PREDECESSOR, 1603),
    ('machine', 'clean'): (None, None, 0),
    ('machine', 'same'): ('machine', MACHINE_BLOCKER, 1603),
    ('machine', 'cross'): ('user', None, 1603),
    ('machine', 'cross-upgrade'): ('user', MACHINE_BLOCKER, 1603),
    ('machine', 'registered-only'): (None, MACHINE_BLOCKER, 1603),
    ('machine', 'same-predecessor'): ('machine', PREDECESSOR, 0),
    ('machine', 'cross-predecessor'): ('user', PREDECESSOR, 1603),
}
PACKAGE = 'sidravia/internal/installation/msi'
ENV = {scope: f'SIDRAVIA_TEST_{scope.upper()}_MSI' for scope in SCOPES}
TEST = 'TestNativePackageScope'
REQUIRED = dict.fromkeys([TEST, *(f'{TEST}/{name}' for name in ENV.values())], ())
EVENTS = 'msi-scope.jsonl'


def inspect(path, expected, digest=None):
    path, facts, report, events = receipt.inputs(path, 'scope.json', EVENTS, expected, digest)
    receipt.verify_events(events, PACKAGE, REQUIRED)
    hashes = report.get('sha256')
    if (type(report.get('schema')) is not int or report['schema'] != 1
            or not isinstance(hashes, dict) or set(hashes) != set(SCOPES)
            or not all(isinstance(h, str) and re.fullmatch('[0-9a-f]{64}', h) for h in hashes.values())
            or hashes['user'] == hashes['machine']):
        raise ValueError('invalid MSI scope receipt or fixture hashes')
    actions = report.get('actions')
    if not isinstance(actions, list):
        raise ValueError('missing MSI actions')
    pending = set(CASES)
    for row in actions:
        if (not isinstance(row, dict) or not isinstance(row.get('scope'), str)
                or not isinstance(row.get('case'), str)
                or (row['scope'], row['case']) not in pending):
            raise ValueError('unexpected or duplicate MSI case')
        scope, case = row['scope'], row['case']
        pending.remove((scope, case))
        visible, prop, result = CASES[scope, case]
        for name in SCOPES:
            if row.get(name) is not (name == visible):
                raise ValueError(f'AppSearch mismatch: {scope} {case} {name}')
        if row.get('property') != prop:
            raise ValueError(f'product detection mismatch: {scope} {case}')
        if type(row.get('result')) is not int or row['result'] != result:
            raise ValueError(f'LaunchConditions mismatch: {scope} {case}')
    if pending:
        raise ValueError('incomplete MSI actions')
    facts.update(required_tests=sorted(REQUIRED), sha256=hashes, actions=actions)
    return {'schema': 1, 'kind': 'native-inspection', 'report': str(path),
            'report_kind': 'windows-msi-scope', 'status': 'passed',
            'source': {'commit': expected}, 'facts': facts}


def check(code):
    if code:
        raise ctypes.WinError(code)


def exercise(msi, package, scope, case):
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        files = {'user': root / 'local/Programs/Sidravia/sidraviactl.exe',
                 'machine': root / 'program/Sidravia/sidraviactl.exe'}
        visible, product_property, _ = CASES[scope, case]
        if visible is not None:
            target = files[visible]
            target.parent.mkdir(parents=True)
            target.write_bytes(b'inert')
        handle = ctypes.c_uint()
        # MSIOPENPACKAGEFLAGS_IGNOREMACHINESTATE, never run an install sequence.
        check(msi.MsiOpenPackageExW(str(package), 1, ctypes.byref(handle)))
        try:
            for key, folder in [('LocalAppDataFolder', 'local'), ('ProgramFiles64Folder', 'program')]:
                check(msi.MsiSetPropertyW(handle, key, str(root / folder) + os.sep))
            if product_property is not None:
                check(msi.MsiSetPropertyW(handle, product_property,
                                          '{12345678-1234-4234-8234-123456789ABC}'))
            check(msi.MsiDoActionW(handle, 'AppSearch'))
            row = dict(scope=scope, case=case, property=product_property)
            for key, name in [('SIDRAVIAEXISTINGFILES', 'user'),
                              ('SIDRAVIAEXISTINGMACHINEFILES', 'machine')]:
                value = ctypes.create_unicode_buffer(1024)
                size = ctypes.c_uint(len(value))
                check(msi.MsiGetPropertyW(handle, key, value, ctypes.byref(size)))
                row[name] = bool(value.value)
            row['result'] = msi.MsiDoActionW(handle, 'LaunchConditions')
            return row
        finally:
            check(msi.MsiCloseHandle(handle))


def fingerprints(paths):
    return {scope: hashlib.sha256(path.read_bytes()).hexdigest() for scope, path in paths.items()}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('fixtures', type=Path)
    parser.add_argument('output', type=Path)
    parser.add_argument('--sha', required=True)
    args = parser.parse_args()
    if os.name != 'nt' or not re.fullmatch('[0-9a-f]{40}', args.sha):
        parser.error('requires Windows and a full lowercase commit SHA')
    paths = {scope: (args.fixtures / f'{scope}.msi').resolve(strict=True) for scope in SCOPES}
    before = fingerprints(paths)
    args.output.mkdir()
    env = os.environ.copy()
    env.update({ENV[name]: str(path) for name, path in paths.items()})
    with (args.output / EVENTS).open('xb') as stream:
        subprocess.run(['go', 'test', '-json', '-count=1', '-run', f'^{TEST}$',
                        './internal/installation/msi'], env=env, stdout=stream, check=True, timeout=300)
    receipt.verify_events(receipt.read(args.output / EVENTS), PACKAGE, REQUIRED)
    msi = ctypes.WinDLL('msi.dll')
    msi.MsiSetInternalUI(2, None)
    actions = [exercise(msi, paths[scope], scope, case) for scope, case in CASES]
    if fingerprints(paths) != before:
        raise ValueError('MSI fixtures changed during checks')
    report = dict(schema=1, sha=args.sha, sha256=before, actions=actions)
    (args.output / 'scope.json').write_text(json.dumps(report), encoding='utf-8')
    print(json.dumps(inspect(args.output, args.sha)))


if __name__ == '__main__':
    main()
