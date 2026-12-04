"""Own an isolated instance of the tracked D520 peer and expose summary evidence."""
import asyncio
from collections import Counter
from contextlib import contextmanager
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import time

from verify_distribution import require

ROOT = Path(__file__).resolve().parent
HOST = '127.0.0.1'
PASSWORD = 'sidravia-fixture-password'
ACCOUNTS = {
    'release-migration': ('synthetic-recovery-one', '02:00:00:00:00:01'),
    'release-secondary': ('synthetic-recovery-two', '02:00:00:00:00:02'),
}


def configuration_ids(mode):
    require(mode in ('ordinary', 'advanced'), 'managed_active_session_mode_invalid')
    return tuple(ACCOUNTS) if mode == 'advanced' else ('release-migration',)


def read_events(trace):
    lines = trace.read_bytes().splitlines(keepends=True)
    # The peer flushes each event. An in-flight final line is outside this observation.
    return [json.loads(line) for line in lines if line.endswith(b'\n')]


def observe_peer(trace, identities):
    events = read_events(trace)
    packets = [row for row in events if row['event'] == 'datagram_received']
    logins = Counter(row['details']['username'] for row in events
                     if row['event'] == 'validation_decision' and
                     row['operation'] == 'login' and row['details'].get('decision') == 'login_success')
    require(packets and all(row['endpoint']['ip'] == HOST for row in packets),
            'managed_peer_observed_non_loopback_or_no_traffic')
    return {identity: logins[ACCOUNTS[identity][0]] for identity in identities}


@contextmanager
def start_peer(mode):
    identities = configuration_ids(mode)
    with tempfile.TemporaryDirectory(prefix='sidravia-recovery-peer-') as temporary:
        root = Path(temporary)
        ready, trace, accounts = (root / name for name in ('ready.json','raw-trace.jsonl','accounts.json'))
        config = json.loads((ROOT / 'recovery-accounts-template.json').read_bytes())
        config['server'].update(session_ttl_seconds=10, server_secret_hex=None)
        example = config['accounts'][0]
        config['accounts'] = [dict(example, username=ACCOUNTS[identity][0], password=PASSWORD,
                                  expected_ipv4=HOST, expected_mac=ACCOUNTS[identity][1])
                              for identity in identities]
        accounts.write_text(json.dumps(config), encoding='utf-8')
        environment = dict(os.environ, PYTHONPATH=str(ROOT / 'mock-source'), PYTHONDONTWRITEBYTECODE='1')
        evidence = {'scope': 'windows-loopback-d520', 'accounts': len(identities)}
        child = subprocess.Popen([sys.executable, __file__, '--accounts', str(accounts), '--listen-host', HOST,
                                  '--port', '0', '--trace-file', str(trace), '--ready-file', str(ready)],
                                 env=environment, stdin=subprocess.PIPE,
                                 stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            deadline = time.monotonic() + 12
            while not ready.exists():
                require(child.poll() is None and time.monotonic() < deadline, 'managed_peer_start_failed')
                time.sleep(.1)
            record = json.loads(ready.read_bytes())
            require(record['status'] == 'ready' and record['host'] == HOST and record['pid'] == child.pid and
                    0 < record['port'] < 65536, 'managed_peer_readiness_mismatch')
            yield record['port'], trace, identities, evidence
        finally:
            child.stdin.close()
            try:
                code = child.wait(timeout=10)
            except subprocess.TimeoutExpired:
                child.kill()
                child.wait(timeout=5)
                code = -1
            stopped = json.loads(ready.read_bytes()) if ready.exists() else {}
            evidence['cleanup'] = code == 0 and stopped.get('status') == 'stopped' and stopped.get('pid') == child.pid
            require(evidence['cleanup'], 'managed_peer_cleanup_unconfirmed')


async def serve_until_parent_closes():
    from drcom520d_mock_server.__main__ import build_argument_parser, serve

    loop = asyncio.get_running_loop()
    server = asyncio.create_task(serve(build_argument_parser().parse_args()))

    def listen_to_parent():
        sys.stdin.buffer.read(1)
        loop.call_soon_threadsafe(server.cancel)

    threading.Thread(target=listen_to_parent, daemon=True).start()
    try:
        await server
    except asyncio.CancelledError:
        pass


if __name__ == '__main__':
    asyncio.run(serve_until_parent_closes())
