"""One native business flow for the frozen Linux GUI portable archive."""

import ast
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time

NS = 'stock-gui-business-proof'


def write(path, data):
    path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + '\n')


def wait(label, check, seconds=9):
    deadline = time.monotonic() + seconds
    while True:
        if result := check():
            return result
        if time.monotonic() >= deadline:
            raise RuntimeError(label)
        time.sleep(.12)


def command(*args, stdin=None):
    result = subprocess.run(args, input=stdin, capture_output=True, text=True, timeout=5)
    if result.returncode:
        raise RuntimeError(f'{Path(args[0]).name} {" ".join(args[1:3])} returned {result.returncode}')
    return result.stdout


def private_spi_address(response, runtime):
    (address,) = ast.literal_eval(response.strip())
    prefix = 'unix:path='
    assert address.startswith(prefix)
    socket = Path(address[len(prefix):].split(',', 1)[0])
    assert socket.parent == Path(runtime) / 'at-spi'
    return address if socket.is_socket() else None


def gui_flow(package, evidence, expected, build_id, version):
    import pyatspi

    from linux_desktop_fixture import business_peer

    result = {'status': 'failed', 'archiveSHA256': expected, 'buildId': build_id, 'stages': []}
    started = time.monotonic()

    def observed(stage, **facts):
        result['stages'].append({'stage': stage, 'seconds': round(time.monotonic() - started, 3), **facts})

    children = []

    def background(name, *args):
        with (evidence / name).open('w') as log:
            process = subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT)
        children.append(process)
        return process

    try:
        os.environ.pop('NO_AT_BRIDGE', None)
        os.environ['SIDRAVIA_NAMESPACE'] = NS
        os.environ['NO_COLOR'] = '1'
        background('atspi.log', '/usr/libexec/at-spi-bus-launcher', '--launch-immediately')
        bus = 'org.a11y.Bus'
        path = '/org/a11y/bus'
        gdbus = ('gdbus', 'call', '--session', '--dest', bus, '--object-path', path, '--method')

        def private_address():
            response = subprocess.run((*gdbus, f'{bus}.GetAddress'), capture_output=True, text=True, timeout=2)
            if response.returncode == 0:
                return private_spi_address(response.stdout, os.environ['XDG_RUNTIME_DIR'])

        os.environ['AT_SPI_BUS_ADDRESS'] = wait('private_accessibility_bus_missing', private_address, 4)
        background('registry.log', '/usr/libexec/at-spi2-registryd')
        wait('private_accessibility_registry_missing', lambda: '(true,)' in command(
            'gdbus', 'call', '--address', os.environ['AT_SPI_BUS_ADDRESS'], '--dest', 'org.freedesktop.DBus',
            '--object-path', '/org/freedesktop/DBus', '--method', 'org.freedesktop.DBus.NameHasOwner',
            'org.a11y.atspi.Registry'), 4)
        command(*gdbus, 'org.freedesktop.DBus.Properties.Set', 'org.a11y.Status', 'IsEnabled', '<true>')
        observed('private-accessibility-bus')

        with tempfile.TemporaryDirectory(dir=package.parent, prefix='peer-') as directory:
            state = package / 'namespaces' / NS
            profiles = state / 'institution-profiles'
            profiles.mkdir(parents=True)
            runtime = state / 'runtime.json'
            port, packets, *_, close_peer = business_peer(Path(directory))
            try:
                profile = json.loads((package / 'institution-profiles/jlu-experimental.json').read_bytes())
                profile.update(institutionProfileId='stock-loopback', displayName='Stock GUI fixture')
                profile.pop('announcement', None)
                protocol = profile['institutionProtocolConfiguration']
                protocol.pop('serverFallbackIPv4', None)
                protocol.update(serverAddress='127.0.0.1', serverPort=port, localPort={'mode': 'system_assigned'})
                write(profiles / 'stock-loopback.json', profile)
                override = Path(directory) / 'override.json'
                write(override, {'schemaVersion': 1, 'reportedMAC': '02:00:00:00:00:01'})

                gui = background('gui.log', str(package / 'sidravia_gui'), '--skip-auto-login', '--start-visible')
                ctl = package / 'sidraviactl'
                info = wait('portable_desktop_runtime_missing', lambda: runtime.exists() and json.loads(runtime.read_text()))
                daemon = info['pid']
                assert (info['buildId'], info['productVersion']) == (build_id, version)
                assert Path(f'/proc/{gui.pid}/exe').resolve(strict=True) == package / 'sidravia_gui'
                assert Path(f'/proc/{daemon}/exe').resolve(strict=True) == package / 'sidraviad'
                state_text = command(ctl, 'daemon', 'status')
                assert 'desktop' in state_text and build_id in state_text and version in state_text
                identity = json.loads(command(ctl, 'update', 'version'))['result']
                assert (identity['buildId'], identity['productVersion']) == (build_id, version)
                observed('stock-desktop-runtime-ready', guiPid=gui.pid, daemonPid=daemon, mode='desktop')

                command(ctl, 'config', 'create', '--id', 'stock-gui-proof', '--name', 'Stock GUI fixture',
                        '--profile', 'stock-loopback', '--username', 'fictional-business', '--password-stdin',
                        '--password-storage', 'plaintext', '--allow-insecure-storage', '--auto-reconnect=false',
                        '--interface-id', 'lo', '--local-ipv4', '127.0.0.1', '--protocol-override-file', override,
                        stdin='fictional-only\n')
                assert '没有 Session' in command(ctl, 'auth', 'list') and not any(packets.values())
                observed('saved-without-starting')

                def search_button(label):
                    for app in pyatspi.Registry.getDesktop(0):
                        if app.get_process_id() != gui.pid:
                            continue
                        pending = [app]
                        while pending:
                            node = pending.pop()
                            if node.name == label and node.getRoleName() in ('button', 'push button'):
                                action = node.queryAction()
                                for index in range(action.nActions):
                                    if action.getName(index) == 'Tap':
                                        return action, index
                            pending.extend(node)

                def click(label):
                    action, index = wait(f'accessible_button_missing:{label}', lambda: search_button(label))
                    assert action.doAction(index)
                    observed('semantic-tap', label=label, pid=gui.pid)

                def socket_inodes():
                    remote = f'0100007F:{port:04X}'
                    return {fields[9] for line in Path('/proc/net/udp').read_text().splitlines()[1:]
                            if (fields := line.split())[2] == remote}

                click('开始连接')

                def connected():
                    if packets['login'] != 1 or packets['keepalive'] < 2:
                        return None
                    listing = command(ctl, 'auth', 'list')
                    match = re.search(r'^- (\S+) \|', listing, re.MULTILINE)
                    if match and '会话（1）' in listing and '（authenticated）' in command(ctl, 'auth', 'status', match[1]):
                        return match[1]

                session = wait('stock_session_not_authenticated', connected, 13)
                fd_links = {fd.readlink().name for fd in Path(f'/proc/{daemon}/fd').iterdir() if fd.exists() or fd.is_symlink()}
                active_sockets = socket_inodes()
                assert len(active_sockets) == 1 and f'socket:[{next(iter(active_sockets))}]' in fd_links
                assert 'Synthetic server notice' in command(ctl, 'auth', 'business', session)
                observed('authenticated-with-business-and-owned-socket', packets=dict(packets))

                click('断开连接')
                wait('stock_session_did_not_stop', lambda: packets['logout'] == 1 and not socket_inodes()
                     and '（suspended）' in command(ctl, 'auth', 'status', session))
                observed('suspended-with-socket-released', packets=dict(packets))

                gui.terminate()
                gui.wait(timeout=5)
                wait('stock_desktop_daemon_not_reaped', lambda: not runtime.exists() and not Path(f'/proc/{daemon}').exists())
                observed('stock-desktop-owner-and-daemon-exited')
            finally:
                close_peer()
                result['finalPackets'] = dict(packets)
            observed('synthetic-peer-port-released')
        result['status'] = 'passed'
    except Exception as error:
        result['reason'] = str(error)
        raise
    finally:
        for child in reversed(children):
            if child.poll() is None:
                child.terminate()
                try:
                    child.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.wait(timeout=3)
        write(evidence / 'business.json', result)


def run(root, archive, output, digest, build_id, version):
    from linux_wayland_isolation import run_session

    if (any(not Path('/usr/libexec', app).is_file() for app in ("at-spi-bus-launcher", "at-spi2-registryd"))
            or not shutil.which("gdbus")):
        return {"status": "blocked", "reason": "native_accessibility_tools_unavailable"}
    check = subprocess.run([sys.executable, "-B", "-c", "import pyatspi"], capture_output=True, timeout=8)
    if check.returncode:
        return {"status": "blocked", "reason": "native_accessibility_python_unavailable"}
    with tempfile.TemporaryDirectory(prefix="sidravia-stock-business-") as directory:
        sandbox = Path(directory)
        with tempfile.TemporaryFile(dir=sandbox) as snapshot:
            with archive.open("rb") as source:
                shutil.copyfileobj(source, snapshot)
            snapshot.seek(0)
            if hashlib.file_digest(snapshot, "sha256").hexdigest() != digest:
                raise ValueError("stock_portable_changed_before_unpack")
            snapshot.seek(0)
            with tarfile.open(fileobj=snapshot, mode="r:gz") as source:
                source.extractall(sandbox, filter="data")
        package, = sandbox.iterdir()
        if (package / "sidravia.layout").read_text() != "sidravia-layout-v1 portable gui\n":
            raise ValueError("stock_portable_layout_mismatch")
        argv = ["bash", "-c", 'ulimit -c 0; exec "$@"', "stock-gui-business", sys.executable, "-B", __file__,
                "--inside", str(package), str(output.resolve()), digest, build_id, version]
        code, _, isolated = run_session(root, argv, output, timeout=55)
    metadata = {"exitCode": code, "isolatedDesktopConfirmed": isolated, "archiveSHA256": digest,
                "buildId": build_id, "temporaryBundleRemoved": not sandbox.exists()}
    if output.exists():
        write(output / "wrapper.json", metadata)
    if not isolated and code != 130:
        return {"status": "blocked", "reason": "private_wayland_runtime_unavailable", **metadata}
    if code == 130:
        return {"status": "interrupted", **metadata}
    outcome_path = output / "business.json"
    if outcome_path.is_file():
        result = json.loads(outcome_path.read_bytes())
        stage_ids = [stage["stage"] for stage in result["stages"]]
        if (code == 0 and result["status"] == "passed" and result["archiveSHA256"] == digest
                and result["buildId"] == build_id and metadata["temporaryBundleRemoved"]
                and "authenticated-with-business-and-owned-socket" in stage_ids
                and "suspended-with-socket-released" in stage_ids
                and "stock-desktop-owner-and-daemon-exited" in stage_ids
                and stage_ids[-1] == "synthetic-peer-port-released"):
            return {"status": "passed", "cleanup": "passed", "stages": result["stages"],
                    "packets": result["finalPackets"], **metadata}
    return {"status": "failed", "reason": "stock_portable_business_acceptance_incomplete", **metadata}


if __name__ == "__main__":
    if len(sys.argv) != 7 or sys.argv[1] != "--inside":
        sys.exit(2)
    gui_flow(Path(sys.argv[2]), Path(sys.argv[3]), *sys.argv[4:])
