"""Verify the hosted installation, ordinary operator probe and final removal."""
import re

import windows_go_receipt as receipt
import windows_service_layout as layout


def cases(parent, children):
    return dict.fromkeys([parent, *(f'{parent}/{child}' for child in children)], ())


OWNERSHIP = cases('TestMachineServiceOwnership', (
    'other_binary', 'ambiguous_path', 'extra_argument', 'other_dispatcher',
    'other_identity', 'shared_process', 'automatic', 'external_dependency'))
OPERATOR_TESTS = dict.fromkeys((
    'TestInstalledControllerInput', 'TestGrantTransactionInterruption', 'TestOperatorControlPermissions',
    'TestOperatorGrantRequiresConfirmation', 'TestOperatorRevocationAfterCrash'), ())
PROBE = cases('TestRegistrationPermissions', (
    'admin_registration', 'service_value_writer', 'service_changes_operator',
    'operator_changes_runtime', 'service_creates_subkeys', 'untrusted_owner',
    'inheritable_permissions'))
PROBE['TestInstalledPipe'] = ()
OPERATOR_STEPS = (
    ('operator_registered', 'wrong_product_rejected', 'replacement_rejected',
     'admin_self_confirmed', 'filtered_token', 'manager_grant'),
    ('ordinary_start',),
    ('other_user_denied',),
    ('ordinary_dial', 'daemon_status'),
    ('ordinary_ctl', 'ordinary_aot'),
    ('ordinary_stop', 'publication_removed'),
    ('provisioned_removal_rejected', 'transaction_recovery'),
    ('verified_control', 'config_write_denied', 'ctl_lifecycle', 'manager_lifecycle'),
    ('unauthorized_control_denied',),
    ('gui_control', 'gui_stop_confirmed', 'gui_service_survived'),
    ('stale_publication_recovered', 'regrant_revoked'),
    ('live_revoke_rejected', 'operator_revoked', 'former_control_denied', 'manager_revoke'),
)
OPERATOR_FLAGS = {key for step in OPERATOR_STEPS for key in step}


def windows_pid(value):
    if not re.fullmatch('[1-9][0-9]{0,9}', value) or int(value) > 0xffffffff:
        raise ValueError('invalid Windows service PID')
    return int(value)


def verify_probe(events):
    # Match only machine-readable fields, independent of Go source locations or prose.
    steps = {}

    def record(test, output):
        if test != 'TestInstalledPipe':
            return
        pairs = re.findall(r'(?<!\S)([a-z_]+)=(\S+)', output)
        fields = dict(pairs)
        flags = OPERATOR_FLAGS.intersection(fields)
        if not flags:
            return
        if len(fields) != len(pairs) or len(steps) >= len(OPERATOR_STEPS):
            raise ValueError('ambiguous ordinary operator evidence')
        expected = OPERATOR_STEPS[len(steps)]
        if flags != set(expected) or any(fields[key] != 'true' for key in flags):
            raise ValueError('inconsistent or out-of-order ordinary operator evidence')
        steps[expected[0]] = fields

    receipt.verify_events(events, 'sidravia/internal/background/winservice', PROBE, on_output=record)
    if len(steps) != len(OPERATOR_STEPS):
        raise ValueError('missing ordinary operator evidence')
    pid = steps['ordinary_start'].get('pid', '')
    dial = steps['ordinary_dial']
    if (dial.get('pid') != pid or dial.get('mode') != 'windows_service'
            or steps['ordinary_ctl'].get('pid') != pid):
        raise ValueError('inconsistent ordinary operator evidence')
    gui = steps['gui_control']
    # A confirmed stop separates generations even when Windows reuses a PID.
    return (windows_pid(pid), windows_pid(gui.get('gui_initial_pid', '')),
            windows_pid(gui.get('gui_final_pid', '')))


def inspect(path, expected, machine, digest=None):
    if not machine or not re.fullmatch('[a-fA-F0-9]{64}', machine):
        raise ValueError('provide the author job --expected-machine-sha256')
    path, facts, meta, ownership, installed, operator, probe = receipt.inputs(
        path, 'service.json', 'ownership.jsonl', expected, digest, 'layout.jsonl', 'operator.jsonl', 'probe.jsonl')
    receipt.verify_runner(meta)
    if (type(meta.get('schema')) is not int or meta['schema'] != 1
            or meta.get('machine_sha256') != machine.lower()):
        raise ValueError('invalid service receipt or author digest mismatch')
    for key in ('registered', 'observed', 'cleanup'):
        if meta.get(key) is not True:
            raise ValueError(f'missing service evidence: {key}')
    receipt.verify_events(ownership, 'sidravia/internal/installation/msi', OWNERSHIP)
    layout.verify(installed)
    receipt.verify_events(operator, 'sidravia/internal/background/winservice', OPERATOR_TESTS)
    facts['operator_tests'] = sorted(OPERATOR_TESTS)
    pid, gui_initial, gui_final = verify_probe(probe)
    facts.update(machine_sha256=machine.lower(), cleanup='passed', registered=True,
                 ordinary_start_pid=pid, other_user_denied=True, daemon_status_pid=pid,
                 ordinary_ctl=True, ordinary_aot=True, client_pid=pid,
                 ordinary_stop=True, publication_removed=True,
                 provisioned_removal_rejected=True, transaction_recovery=True,
                 gui_control=True, gui_initial_pid=gui_initial, gui_final_pid=gui_final,
                 gui_stop_confirmed=True, gui_service_survived=True,
                 verified_control=True, config_write_denied=True, ctl_lifecycle=True,
                 manager_lifecycle=True, unauthorized_control_denied=True,
                 stale_publication_recovered=True, regrant_revoked=True)
    for step in (OPERATOR_STEPS[0], OPERATOR_STEPS[-1]):
        facts.update(dict.fromkeys(step, True))
    return {'schema': 1, 'kind': 'native-inspection', 'report': str(path),
            'report_kind': 'windows-service', 'status': 'passed',
            'source': {'commit': expected}, 'facts': facts}
