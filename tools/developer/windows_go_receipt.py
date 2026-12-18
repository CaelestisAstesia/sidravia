"""Inspect a single Windows native go test -json invocation."""
import hashlib
import io
import json
from pathlib import Path
import re
import stat
import zipfile
import zlib


PROFILES = {
    'windows-scm': ('scm-controller.jsonl', {
        'TestNativeSCMController': (),
        'TestNativeSCMController/minimum_rights_pending_and_idempotency': (
            'stale_stop_wait_rejected=true replacement_running=true',
            'query_only=verified start_without_stop=verified stop_without_start=verified '
            'second_sid_denied=true idempotency=verified opposite_pending=verified '
            'parent_deadlines=verified process_exit=0'),
        'TestNativeSCMController/missing_and_startup_failure': (
            'missing=distinct runtime_startup_failure=distinct submitted_ownership_preserved=true',),
        'TestNativeSCMController/default_pending_deadline': (
            'background_deadline=30s elapsed_ms=29000..32000',
            'late_start_query_only=true scm_pid_match=true'),
        'TestSCMControllerInput': (),
    }),
    'windows-gui-pipe': ('windows-gui-pipe.jsonl', {
        'TestNativeReadOnlyPipeCTL': (
            'actual_ctl=daemon_status_and_auth_watch typed_event=rendered designated_sid=query_only '
            'ordinary_other_sid=denied protected_publication=removed',),
        'TestNativeReadOnlyPipeGUI': (
            'same_pid_stale_generation_rejected=true',
            'previous_generation_rejected=true',
            'flutter_message_client=typed_status state_event=session_removed subscription_closed=true '
            'bridge_joined=true ordinary_sid=verified scm_generations=2'),
    }),
}


def read(path):
    with path.open('rb') as stream:
        data = stream.read(4194305)
    if len(data) > 4194304:
        raise ValueError('oversized native receipt')
    return data


def artifact_inputs(path, members, digest):
    if not digest or not re.fullmatch('sha256:[0-9a-f]{64}', digest):
        raise ValueError('provide the trusted Actions --artifact-digest sha256:...')
    data = read(path)
    if 'sha256:' + hashlib.sha256(data).hexdigest() != digest:
        raise ValueError('artifact digest mismatch')
    # Parse the same bytes that were checked, without extracting or reopening the ZIP.
    try:
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            names = set()
            for entry in archive.infolist():
                name = entry.filename
                if (name.casefold() in names or not re.fullmatch(r'[A-Za-z0-9_-]+[.][A-Za-z0-9]+', name)
                        or entry.orig_filename != name or stat.S_ISLNK(entry.external_attr >> 16)
                        or entry.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED)):
                    raise ValueError('unexpected Windows native ZIP member')
                names.add(name.casefold())
            root = zipfile.Path(archive)
            return [read(root / member) for member in members]
    except (zipfile.BadZipFile, RuntimeError, zlib.error, KeyError, FileNotFoundError) as error:
        raise ValueError('invalid Windows native ZIP') from error


def inputs(path, metadata_name, filename, expected, digest, *extra):
    if not expected or not re.fullmatch('[0-9a-f]{40}', expected):
        raise ValueError('provide a full lowercase --expected-sha')
    path = Path(path).resolve()
    members = (metadata_name, filename, *extra)
    facts = {}
    if path.is_dir():
        if digest is not None:
            raise ValueError('--artifact-digest requires the original ZIP')
        metadata, *events = [read(path / member) for member in members]
        path = path / (metadata_name if extra else filename)
        facts['candidate_identity'] = metadata_name + ' only'
    else:
        metadata, *events = artifact_inputs(path, members, digest)
        facts.update(candidate_identity=metadata_name + ' and supplied ZIP digest', artifact_digest=digest)
    runner = json.loads(metadata.decode('utf-8-sig'))
    if not isinstance(runner, dict) or runner.get('sha') != expected:
        raise ValueError('unexpected candidate')
    return path, facts, runner, *events


def verify_events(events, package, required, *, on_output=None):
    active = set()
    passed = set()
    pending = {test: list(messages) for test, messages in required.items()}
    finished = False
    for number, line in enumerate(events.decode('utf-8-sig').splitlines(), 1):
        event = json.loads(line)
        error = ValueError(f'invalid or unsuccessful Go event at line {number}')
        if (finished or not isinstance(event, dict)
                or event.get('Package') != package):
            raise error
        action = event.get('Action')
        test = event.get('Test', '')
        if 'Test' in event and (not isinstance(test, str) or not test):
            raise error
        if number == 1:
            if action != 'start' or test:
                raise error
        elif action == 'run' and test and test not in active | passed:
            active.add(test)
        elif action == 'output' and (not test or test in active):
            output = event.get('Output')
            if not isinstance(output, str):
                raise error
            if on_output and test:
                on_output(test, output)
            log = re.fullmatch(r'\s*\w+\.go:\d+: (.+)', output.rstrip())
            if not log or not pending.get(test):
                continue
            message = log[1]
            deadline = re.fullmatch(r'background_deadline=30s elapsed_ms=([0-9]{5})', message)
            if message.startswith('background_deadline='):
                if not deadline or not 29000 <= int(deadline[1]) <= 32000:
                    raise error
                message = 'background_deadline=30s elapsed_ms=29000..32000'
            if message == pending[test][0]:
                pending[test].pop(0)
        elif action == 'pass' and test in active:
            if pending.get(test):
                raise ValueError(f'{test} missing evidence: {pending[test][0]}')
            active.remove(test)
            passed.add(test)
        elif action == 'pass' and not test and not active:
            finished = True
        else:
            raise error
    if not finished or required.keys() - passed:
        raise ValueError('missing package pass or required native tests')


def verify_runner(runner, *, architectures=('X64',)):
    if (runner.get('runner') != 'github-hosted' or runner.get('os') != 'Windows'
            or runner.get('arch') not in architectures or runner.get('admin') is not True):
        raise ValueError('unexpected Windows runner')


def inspect(path, kind, expected, digest=None):
    filename, required = PROFILES[kind]
    path, facts, runner, events = inputs(path, 'runner.json', filename, expected, digest)
    verify_runner(runner)
    verify_events(events, 'sidravia/internal/background/winservice', required)
    facts['required_tests'] = sorted(required)
    return {'schema': 1, 'kind': 'native-inspection', 'report': str(path),
            'report_kind': kind, 'status': 'passed', 'source': {'commit': expected},
            'facts': facts}
