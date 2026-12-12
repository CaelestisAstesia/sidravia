"""Verify the hosted installation, ordinary operator probe and final removal."""
import re

import windows_go_receipt as receipt
import windows_service_layout as layout


def cases(parent, children):
    return dict.fromkeys([parent, *(f'{parent}/{child}' for child in children)], ())


OWNERSHIP = cases('TestMachineServiceOwnership', (
    'other_binary', 'ambiguous_path', 'extra_argument', 'other_dispatcher',
    'other_identity', 'shared_process', 'automatic', 'external_dependency'))
PROBE = cases('TestRegistrationPermissions', (
    'admin_registration', 'service_value_writer', 'service_changes_operator',
    'operator_changes_runtime', 'service_creates_subkeys', 'untrusted_owner',
    'inheritable_permissions'))
PROBE['TestInstalledPipe'] = ()


def verify_probe(events):
    # Match only machine-readable fields, independent of Go source locations or prose.
    steps = []

    def record(test, output):
        if test != 'TestInstalledPipe':
            return
        pairs = re.findall(r'(?<!\S)([a-z_]+)=(\S+)', output)
        fields = dict(pairs)
        for key in ('ordinary_start', 'other_user_denied', 'ordinary_dial', 'ordinary_ctl', 'ordinary_aot', 'ordinary_stop'):
            if key in fields:
                if len(fields) != len(pairs):
                    raise ValueError('ambiguous ordinary operator evidence')
                steps.append(fields)
                break

    receipt.verify_events(events, 'sidravia/internal/background/winservice', PROBE, on_output=record)
    if len(steps) != 5:
        raise ValueError('missing or duplicate ordinary operator evidence')
    start, denied, dial, clients, stop = steps
    pid = start.get('pid', '')
    if (start.get('ordinary_start') != 'true' or not re.fullmatch('[1-9][0-9]{0,9}', pid)
            or int(pid) > 0xffffffff or denied.get('other_user_denied') != 'true'
            or dial.get('ordinary_dial') != 'true' or dial.get('daemon_status') != 'true'
            or dial.get('pid') != pid or dial.get('mode') != 'windows_service'
            or clients.get('ordinary_ctl') != 'true' or clients.get('ordinary_aot') != 'true'
            or clients.get('pid') != pid
            or stop.get('ordinary_stop') != 'true' or stop.get('publication_removed') != 'true'):
        raise ValueError('inconsistent ordinary operator evidence')
    return int(pid)


def inspect(path, expected, machine, digest=None):
    if not machine or not re.fullmatch('[a-fA-F0-9]{64}', machine):
        raise ValueError('provide the author job --expected-machine-sha256')
    path, facts, meta, ownership, installed, probe = receipt.inputs(
        path, 'service.json', 'ownership.jsonl', expected, digest, 'layout.jsonl', 'probe.jsonl')
    receipt.verify_runner(meta)
    if (type(meta.get('schema')) is not int or meta['schema'] != 1
            or meta.get('machine_sha256') != machine.lower()):
        raise ValueError('invalid service receipt or author digest mismatch')
    for key in ('registered', 'observed', 'cleanup'):
        if meta.get(key) is not True:
            raise ValueError(f'missing service evidence: {key}')
    receipt.verify_events(ownership, 'sidravia/internal/installation/msi', OWNERSHIP)
    layout.verify(installed)
    pid = verify_probe(probe)
    facts.update(machine_sha256=machine.lower(), cleanup='passed', registered=True,
                 ordinary_start_pid=pid, other_user_denied=True, daemon_status_pid=pid,
                 ordinary_ctl=True, ordinary_aot=True, client_pid=pid,
                 ordinary_stop=True, publication_removed=True)
    return {'schema': 1, 'kind': 'native-inspection', 'report': str(path),
            'report_kind': 'windows-service', 'status': 'passed',
            'source': {'commit': expected}, 'facts': facts}
