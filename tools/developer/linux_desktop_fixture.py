"""Owned Linux desktop fixture; invoked only by dev.py linux --integration."""
import contextlib
import hashlib
import http.server
import json
import os
import re
from pathlib import Path
import signal
import shutil
import socket
import struct
import subprocess
import tempfile
import threading
import tarfile
import time
import uuid


def wait_for(condition, label, timeout=20):
    deadline = time.monotonic() + timeout
    while not condition():
        if time.monotonic() >= deadline:
            raise RuntimeError(f"timeout: {label}")
        time.sleep(.05)


def business_peer(evidence):
    """Small synthetic exchange, only loopback and fictional login material."""
    peer = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    peer.bind(("127.0.0.1", 0))
    peer.settimeout(.1)
    port = peer.getsockname()[1]
    stopping = threading.Event()
    counts = dict(login=0, keepalive=0, logout=0)
    snapshot = evidence / 'business-packets.json'
    pending = snapshot.with_suffix('.tmp')

    def publish():
        pending.write_text(json.dumps(counts))
        pending.replace(snapshot)

    publish()

    def serve():
        token = 0
        while not stopping.is_set():
            try:
                request, address = peer.recvfrom(4096)
            except socket.timeout:
                continue
            except OSError:
                return
            if not request:
                continue
            responses = []
            packet = None
            if len(request) == 20 and request[0] == 1:
                response = bytearray(44)
                response[0] = 2
                response[1:4] = request[1:4]
                response[4:8] = bytes.fromhex("11223344")
                responses = [response]
            elif request[0] == 3 and len(request) >= 20:
                packet = 'login'
                token = int.from_bytes(request[4:6], "little")
                response = bytearray(64)
                response[0] = 4
                response[9:17] = struct.pack("<II", 123456, 12345)
                response[23:39] = bytes(range(1,17))
                response[43] = 1
                responses = [response]
            elif request[0] == 255:
                response = bytearray(20)
                response[0], response[2], response[4] = 7, 20, 6
                responses = [response]
            elif request[0] == 7 and len(request) == 40:
                packet = 'keepalive'
                response = bytearray(request)
                response[5] += 1
                response[16:24] = bytes(range(1,9))
                body = b"Synthetic server notice\x00"
                padded = body + b"\x00" * (len(body) % 2)
                checksum = sum(struct.unpack("<" + "H"*(len(padded)//2), padded))*token & 65535
                responses = [response, b"M8" + struct.pack("<H", checksum) + body]
            elif len(request) == 80 and request[:2] == b"\x06\x01":
                packet = 'logout'
                responses = [bytes([4]) + bytes(38)]
            if packet is not None:
                counts[packet] += 1
                publish()
            for response in responses:
                peer.sendto(response, address)
    worker = threading.Thread(target=serve, daemon=True)
    worker.start()
    def close():
        stopping.set()
        worker.join(timeout=1)
        peer.close()
        if worker.is_alive():
            raise RuntimeError('business peer did not finish')
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as probe:
            probe.bind(('127.0.0.1', port))

    return port, counts, close


BUSINESS_STAGES = (
    'bootstrap', 'form', 'first-connect', 'first-disconnect',
    'reconnect', 'ctl-observation', 'second-disconnect', 'multi-config-form',
    'multi-connect-other', 'ordinary-automation-controls', 'multi-connect-original',
    'ordinary-catalog-edit-delete', 'window-exit', 'complete',
)


def sha256_file(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def business_progress(owned):
    progress = owned / 'business-progress.jsonl'
    if not progress.exists():
        return []
    completed = []
    for stage, line in zip(BUSINESS_STAGES, progress.read_text().splitlines()):
        try:
            step = json.loads(line)
        except ValueError:
            break  # A killed writer can leave a partial line.
        if (not isinstance(step, dict) or step.get('stage') != stage
                or type(step.get('elapsedMs')) is not int or step['elapsedMs'] < 0):
            break
        completed.append({'stage': stage, 'elapsedMs': step['elapsedMs']})
    return completed


def business_observation(owned):
    try:
        observed = json.loads((owned / 'business-observation.json').read_text())
    except (FileNotFoundError, ValueError):
        return {}
    if not isinstance(observed, dict):
        return {}

    states = ('authenticated', 'authenticating', 'blocked_by_error',
              'stopping', 'suspended', 'waiting_before_retry', 'waiting_for_network')
    categories = {
        'guiConnection': ('bootstrapping', 'ready', 'stale', 'failed', 'unsupported'),
        'guiSession': states,
        'ctlSession': ('authenticated', 'suspended'),
    }
    safe = {key: observed[key] for key, allowed in categories.items()
            if observed.get(key) in allowed}
    safe.update({key: observed[key] for key in ('businessCurrent', 'balanceVisible', 'noticeVisible')
                 if type(observed.get(key)) is bool})
    return safe


def finish_business_processes(owned, namespace, runtime, receipt):
    # The production daemon starts in a new session. Match both unique
    # ownership markers before sending a signal through a PID-reuse-safe fd.
    markers = {os.fsencode(f'SIDRAVIA_GUI_FIXTURE={owned}'),
               os.fsencode(f'SIDRAVIA_NAMESPACE={namespace}')}
    names = {'sidraviad', 'sidravia_gui', 'sidraviactl'}

    def process_handles():
        for process in Path('/proc').iterdir():
            if not process.name.isdecimal():
                continue
            with contextlib.suppress(ProcessLookupError, FileNotFoundError, PermissionError):
                if (process / 'comm').read_text().strip() not in names:
                    continue
                fd = os.pidfd_open(int(process.name))
                try:
                    if markers.issubset((process / 'environ').read_bytes().split(b'\0')):
                        yield fd
                finally:
                    os.close(fd)

    def processes_gone():
        with contextlib.closing(process_handles()) as handles:
            return next(handles, None) is None

    try:
        wait_for(lambda: not runtime.exists() and processes_gone(),
                 'owned GUI and daemon exit with runtime removed', timeout=10)
    except RuntimeError:
        # A forced recovery cannot stand in for successful shutdown.
        receipt['processCleanup'] = 'forced-or-stale'
        for fd in process_handles():
            with contextlib.suppress(ProcessLookupError):
                signal.pidfd_send_signal(fd, signal.SIGKILL)
        wait_for(processes_gone, 'owned business processes killed', timeout=5)
        raise
    receipt['processCleanup'] = 'exited-runtime-removed'


class DesktopEntryChild:
    """Owned Gio-spawned child with explicit wait/reap, like Popen's subset."""
    def __init__(self, pid):
        self.pid = pid
        self.returncode = None
    def poll(self):
        if self.returncode is None:
            pid, status = os.waitpid(self.pid, os.WNOHANG)
            if pid:
                self.returncode = os.waitstatus_to_exitcode(status)
        return self.returncode
    def wait(self, timeout):
        wait_for(lambda: self.poll() is not None, 'owned desktop child exit', timeout)
        return self.returncode
    def terminate(self):
        os.kill(self.pid, signal.SIGTERM)
    def kill(self):
        os.kill(self.pid, signal.SIGKILL)


def run(root, flutter, environment, source_before, source_metadata, portable_archive=None, *, expected_sha256=None, business=False):
    if not business:
        from gi.repository import Gio, GLib
    evidence = Path(tempfile.mkdtemp(prefix="linux-desktop-fixture-", dir=root / ".local"))
    owned = evidence
    if business:
        if portable_archive is not None:
            raise ValueError("business integration tests source, not a portable archive")
        owned = evidence / 'sandbox'
        owned.mkdir(mode=0o700)
        # Keep caller-supplied Sidravia settings out of the synthetic installation.
        environment = {
            key: value for key, value in environment.items()
            if not key.startswith('SIDRAVIA_') or key == 'SIDRAVIA_CORE_DIRECTORY'
        }
        environment.update(SIDRAVIA_GUI_BUSINESS_FIXTURE='1', GIO_USE_VFS='local',
                           GTK_USE_PORTAL='0', NO_AT_BRIDGE='1')
    namespace = "linux-gui-test-" + uuid.uuid4().hex[:12]
    (owned / "fixture-owner").write_text(namespace)
    env = dict(environment, SIDRAVIA_NAMESPACE=namespace, SIDRAVIA_GUI_FIXTURE=str(owned), GDK_BACKEND="wayland", G_MESSAGES_DEBUG="all")
    if environment.get("SIDRAVIA_GUI_WAYLAND_TRACE") == "1":
        env["WAYLAND_DEBUG"] = "client"
    for key, folder in (("XDG_CONFIG_HOME", "config"), ("XDG_CACHE_HOME", "cache"), ("XDG_DATA_HOME", "data"), ("XDG_STATE_HOME", "state")):
        env[key] = str(owned / folder)
        (owned / folder).mkdir()
    home = owned / 'home'
    home.mkdir()
    env['HOME'] = str(home)
    env['PATH'] = str(home / '.local/bin') + os.pathsep + env.get('PATH', '')
    env['PUB_CACHE'] = environment.get('PUB_CACHE', str(Path(environment['HOME']) / '.pub-cache'))
    state = Path(env["XDG_CONFIG_HOME"]) / "Sidravia" / "namespaces" / namespace
    desktop_only = portable_archive is not None and portable_archive.name.endswith("-desktop-portable.tar.xz")
    package_root = None
    archive_sha256 = None
    if portable_archive is not None:
        # Input has already passed the distribution consumer; still reject links
        # and traversal at extraction. Keep this fixture under the project.
        extracted = owned / 'extracted with spaces'
        extracted.mkdir()
        with tempfile.TemporaryFile(dir=owned) as snapshot:
            with portable_archive.open('rb') as incoming:
                shutil.copyfileobj(incoming, snapshot)
            snapshot.seek(0)
            archive_sha256 = hashlib.file_digest(snapshot, 'sha256').hexdigest()
            if archive_sha256 != expected_sha256:
                raise ValueError('package does not match the verified producer receipt')
            snapshot.seek(0)
            with tarfile.open(fileobj=snapshot, mode='r:xz') as archive:
                archive.extractall(extracted, filter='data')
        package_root, = extracted.iterdir()
        if (package_root / 'sidravia.layout').read_bytes() != b'sidravia-layout-v1 portable gui\n':
            raise RuntimeError('missing portable marker')
        state = package_root / 'namespaces' / namespace
    profiles = state / "institution-profiles"
    profiles.mkdir(parents=True)
    # Use the public protocol shape, replace every network endpoint before use.
    profile_name = "jlu-521d.json" if business else "jlu-compat-520d.json"
    profile = json.loads((root / "internal/connection/profile/data" / profile_name).read_text())
    profile.update(institutionProfileId="linux-loopback", displayName="Linux synthetic loopback")
    profile.pop("announcement", None)
    protocol = profile["institutionProtocolConfiguration"]
    protocol.pop("serverFallbackIPv4", None)
    protocol.update(serverAddress="127.0.0.1", serverPort=9, localPort={"mode": "system_assigned"})
    (profiles / "linux-loopback.json").write_text(json.dumps(profile))
    runtime = state / "runtime.json"
    events = []
    if desktop_only:
        if any(p.name.lower() in ('sidraviactl','sidraviactl.exe') for p in package_root.rglob('*')):
            raise RuntimeError("unexpected CTL in desktop package")
        # Use the binaries required by the host only, with no fallback to its installed CTL.
        path = owned / 'bin'
        path.mkdir()
        for name in ('xdg-open', 'uname', 'sh', 'env', 'gio', 'bwrap', 'dbus-proxy', 'xdg-dbus-proxy'):
            target = shutil.which(name)
            if target: (path / name).symlink_to(target)
        env['PATH'] = str(path)
        if shutil.which('sidraviactl', path=env['PATH']):
            raise RuntimeError("unexpected CTL in fixture PATH")
        events.append('package-and-PATH-without-ctl')
    if portable_archive is not None and not desktop_only:
        # The normal CLI must refuse deployment even with valid arguments.
        retired = subprocess.run([str(package_root / 'sidraviactl'), 'update', 'download', '--candidate', '1:2'],
                                 env=env, capture_output=True, text=True, timeout=15)
        if retired.returncode == 0 or json.loads(retired.stdout).get('code') != 'portable_download_only':
            raise RuntimeError('portable distribution still accepts update downloads')
        events.append('portable-update-download-refused')

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            (owned / "notice-requested").touch()
            self.send_response(200)
            self.send_header("Content-Type", "text/html; charset=utf-8")
            self.end_headers()
            self.wfile.write(b'<!doctype html><style>:root{color-scheme:light dark}</style><title>Sidravia fixture</title><h1>Local announcement fixture</h1>')
        def log_message(self, *args):
            pass

    server = None
    bus = None
    if not business:
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        env["SIDRAVIA_GUI_HTTP_PORT"] = str(server.server_port)
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        bus = Gio.bus_get_sync(Gio.BusType.SESSION, None)
    gui = None
    headless_attempted = False

    def command(argv, name, cwd=root / "gui", timeout=240):
        log_path = owned / (name + '.log')
        # The business report retains only explicit fields. Flutter's raw
        # output may include widget diagnostics and stays out of the receipt.
        with log_path.open('w') as output:
            process = subprocess.Popen(argv, cwd=cwd, env=env, stdout=output,
                                       stderr=subprocess.STDOUT, start_new_session=True)

            def exited():
                # Keep the group leader unreaped until signalling is done,
                # so the PID cannot be recycled as a different group.
                return os.waitid(os.P_PID, process.pid, os.WEXITED | os.WNOWAIT | os.WNOHANG)

            try:
                wait_for(exited, name, timeout=timeout)
            except RuntimeError:
                if business:
                    receipt['flutterTimedOut'] = True
                raise
            finally:
                with contextlib.suppress(ProcessLookupError):
                    os.killpg(process.pid, signal.SIGTERM)
                with contextlib.suppress(RuntimeError):
                    wait_for(exited, f'{name} termination', timeout=5)
                with contextlib.suppress(ProcessLookupError):
                    os.killpg(process.pid, signal.SIGKILL)
                code = process.wait(timeout=5)
                if business:
                    receipt['flutterExitCode'] = code
        if code:
            path = evidence / 'result.json' if business else log_path
            raise RuntimeError(f"{name} failed ({code}); see {path}")
        events.append(name)

    def call(service, path, interface, method, parameters=None):
        return bus.call_sync(service, path, interface, method, parameters, None, Gio.DBusCallFlags.NONE, 3000, None).unpack()

    def menu_action(label, ready_label=None):
        owner = [None, None]
        def registered():
            items = call("org.kde.StatusNotifierWatcher", "/StatusNotifierWatcher", "org.freedesktop.DBus.Properties", "Get", GLib.Variant("(ss)", ("org.kde.StatusNotifierWatcher", "RegisteredStatusNotifierItems")))[0]
            for item in items:
                service, separator, suffix = item.partition("/")
                try:
                    process = call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "GetConnectionUnixProcessID", GLib.Variant("(s)", (service,)))[0]
                    if process == gui.pid:
                        owner[:] = [service, "/" + suffix if separator else "/StatusNotifierItem"]
                        return True
                except GLib.Error:
                    continue
            return False
        wait_for(registered, "owned StatusNotifier registration", timeout=5)
        service, item_path = owner
        icon = call(service, item_path, "org.freedesktop.DBus.Properties", "Get", GLib.Variant("(ss)", ("org.kde.StatusNotifierItem", "IconName")))[0]
        expected_icon = binary.parent / "data/icons/sidravia.png"
        if icon != str(expected_icon) or expected_icon.read_bytes() != (root / "gui/linux/runner/resources/sidravia.png").read_bytes():
            raise RuntimeError("tray application icon does not match the accepted resource")
        menu = call(service, item_path, "org.freedesktop.DBus.Properties", "Get", GLib.Variant("(ss)", ("org.kde.StatusNotifierItem", "Menu")))[0]
        def get_layout():
            return call(service, menu, "com.canonical.dbusmenu", "GetLayout", GLib.Variant("(iias)", (0, -1, [])))[1]
        def ready():
            if ready_label is not None:
                return any(ready_label in node[1].get("label", "") for node in get_layout()[2])
            return any(node[1].get("label", "").startswith("尚未配置") or (portable_archive is not None and "未连接" in node[1].get("label", "")) for node in get_layout()[2])
        # runtime.json precedes completion of GUI bootstrap. Wait for the actual
        # shared read model, otherwise exit correctly asks to cancel startup.
        wait_for(ready, "GUI snapshot reflected in real tray")
        layout = get_layout()
        def find(node):
            item, properties, children = node
            if properties.get("label") == label:
                return item
            for child in children:
                found = find(child)
                if found is not None:
                    return found
            return None
        item = find(layout)
        if item is None:
            raise RuntimeError(f"missing tray action {label}")
        call(service, menu, "com.canonical.dbusmenu", "Event", GLib.Variant("(isvu)", (item, "clicked", GLib.Variant("i", 0), 0)))

    def launch_entry():
        entry, = (Path(env['XDG_CONFIG_HOME']) / 'autostart').glob('*.desktop')
        application = Gio.DesktopAppInfo.new_from_filename(str(entry))
        context = Gio.AppLaunchContext()
        for key, value in env.items(): context.setenv(key,value)
        children = []
        launched = application.launch_uris_as_manager([],context,
            GLib.SpawnFlags.DO_NOT_REAP_CHILD | GLib.SpawnFlags.STDOUT_TO_DEV_NULL | GLib.SpawnFlags.STDERR_TO_DEV_NULL,
            None,None,lambda app,child,data:children.append(child),None)
        if not launched or len(children)!=1: raise RuntimeError('owned XDG desktop launch failed')
        return DesktopEntryChild(children[0])

    receipt = {"source": source_before, "source_unchanged": False, "scenarioPassed": False, "passed": False,
               "namespace": namespace, "events": events, "campusAuthentication": False,
               "realAccountAutostart": False, "wayland": env.get("WAYLAND_DISPLAY"),
               "portableArchive": str(portable_archive) if portable_archive else None}
    if archive_sha256 is not None:
        receipt["portableArchiveSHA256"] = archive_sha256
    close_business = None
    if business:
        receipt = {
            'source': {key: source_before[key] for key in ('commit', 'dirty', 'source_fingerprint')},
            'source_unchanged': None, 'scenarioPassed': False, 'passed': False,
            'host': 'flutter-integration-linux-wayland',
            'events': events, 'packets': {}, 'stages': [], 'artifacts': {},
        }
    try:
        if business:
            # No service directories on this bus: the fixture cannot start or
            # reach the user's keyring, systemd session, or desktop notifications.
            bus_config = owned / 'bus.conf'
            bus_config.write_text('''<busconfig>
  <type>session</type><listen>unix:tmpdir=/tmp</listen>
  <policy context="default">
    <allow send_destination="*"/><allow receive_sender="*"/><allow own="*"/>
  </policy>
</busconfig>
''')
            port, packets, close_business = business_peer(owned)
            receipt['packets'] = packets
            profile['institutionProtocolConfiguration']['serverPort'] = port
            (profiles / 'linux-loopback.json').write_text(json.dumps(profile))
            command(['dbus-run-session', f'--config-file={bus_config}', '--',
                     flutter, 'test', '--no-pub', '-d', 'linux',
                     'integration_test/linux_business_test.dart'], 'business-real-chain')
            receipt['stages'] = business_progress(owned)
            if [step['stage'] for step in receipt['stages']] != list(BUSINESS_STAGES):
                raise RuntimeError('business phase evidence incomplete')
            from linux_development import linux_gui_bundle
            debug_bundle = linux_gui_bundle(root).parent.parent / 'debug/bundle'
            for name in ('sidravia_gui', 'sidraviad', 'sidraviactl',
                         'sidraviamanager', 'data/flutter_assets/kernel_blob.bin'):
                receipt['artifacts'][name] = sha256_file(debug_bundle / name)
            receipt['observedConfigurationCount'] = 2
            receipt['maxObservedActiveSessions'] = 1
            receipt['desktopBootstrapAndSwitchWithoutCtl'] = True
            wait_for(lambda: not runtime.exists(), "business daemon cleanup")
            source_after = source_metadata()
            unchanged = all(source_before[key] == source_after[key] for key in ("commit", "status", "source_fingerprint"))
            receipt['source_unchanged'] = unchanged
            if not unchanged:
                raise RuntimeError("source changed during business verification")
            receipt.update(source_unchanged=True, scenarioPassed=True, passed=True)
            return 0
        if portable_archive is None:
            command([flutter, "test", "--no-pub", "-d", "linux", "integration_test/linux_desktop_test.dart"], "production-main-integration")
            wait_for(lambda: not runtime.exists(), "integration daemon cleanup")
            env["SIDRAVIA_GUI_RESTORED"] = "1"
            command([flutter, "test", "--no-pub", "-d", "linux", "integration_test/linux_desktop_test.dart"], "production-main-restart-preferences-hidden-window")
            wait_for(lambda: not runtime.exists(), "second integration daemon cleanup")
            preferences = json.loads((state / "preferences.json").read_text())
            if preferences["appearanceMode"] != "dark":
                raise RuntimeError("persisted appearance mismatch")
            from verification_commands import product_version
            from linux_development import build_linux_gui, linux_gui_bundle
            bundle = linux_gui_bundle(root)
            build_linux_gui(lambda args: command([flutter, *args], "release-build"),
                            bundle, product_version(root))
            binary = bundle / "sidravia_gui"
        else:
            binary = package_root / 'sidravia_gui'
            dart = str(Path(flutter).resolve().parent / 'cache/dart-sdk/bin/dart')
            def driver(operation):
                command([dart,'run','tool/linux_desktop_contract_driver.dart',operation,str(runtime)],'portable-'+operation)
            # The Runner can load libraries before refusing to start the GUI and daemon.
            seal = package_root / 'sidravia.update'
            seal.write_text('synthetic-interrupted-update\n')
            blocked = subprocess.run([str(binary), '--skip-auto-login'], env=env,
                                     capture_output=True, text=True, timeout=10)
            if blocked.returncode != 1 or 'startup admission is unavailable' not in blocked.stderr or runtime.exists():
                raise RuntimeError('portable Runner startup seal was bypassed')
            seal.unlink()
            events.append('portable-runner-refused-sealed-directory')
            if not desktop_only: driver('path-enable')
            if not desktop_only: command(['/bin/bash','--noprofile','--norc','-c','command -v sidraviactl && sidraviactl --help'],'owned-path-commands',cwd=owned)
            if not desktop_only: events.append('owned-HOME-command-links-executed-in-new-shell')
        def gui_generation(pid):
            stat = Path(f'/proc/{pid}/stat').read_text()
            return stat[stat.rfind(')') + 2:].split()[19]

        def assert_identity_rejected(owner_pid, owner_start, operation):
            result = subprocess.run(
                [str(binary.parent / 'sidraviad'), 'gui', operation, '--owner-pid', str(owner_pid)],
                env=dict(env, SIDRAVIA_DESKTOP_OWNER_START=owner_start),
                capture_output=True, text=True, timeout=12)
            if result.returncode != 10 or result.stdout:
                raise RuntimeError(f'GUI {operation} returned unexpected output for an invalid owner')
            if json.loads(result.stderr)['error']['code'] != 'invalid_client_identity':
                raise RuntimeError(f'GUI {operation} did not reject the desktop identity')

        def start_gui():
            log = (owned / f"gui-{len(events)}.log").open("w")
            process = subprocess.Popen([str(home / ".local/bin/sidravia_gui") if portable_archive and not desktop_only else str(binary), "--skip-auto-login", "--start-visible"], env=dict(env, WAYLAND_DEBUG="client"), stdout=log, stderr=subprocess.STDOUT)
            log.close()
            return process
        def wait_clean_exit(process, timeout):
            status = process.wait(timeout=timeout)
            if status != 0:
                raise RuntimeError(f"GUI exited abnormally after tray exit: {status}")

        normal_trace = owned / f"gui-{len(events)}.log"
        gui = start_gui()
        wait_for(runtime.exists, "release GUI real daemon")
        daemon = json.loads(runtime.read_text())["pid"]
        owner_start = gui_generation(gui.pid)
        for operation in ('bootstrap', 'restart'):
            assert_identity_rejected(gui.pid, str(int(owner_start) + 1), operation)
        if json.loads(runtime.read_text())["pid"] != daemon:
            raise RuntimeError('invalid desktop owner changed the running daemon')
        events.append('wrong-owner-generation-rejected-before-bootstrap-and-restart')
        if portable_archive is not None:
            if not os.path.samefile(f'/proc/{gui.pid}/exe', binary):
                raise RuntimeError('public command did not start the bundled Runner')
            if (Path(env['XDG_CACHE_HOME']) / 'Sidravia/updates/operations').exists():
                raise RuntimeError('portable startup reopened the retired update operation store')
            events.append('verified-bundled-runner-without-update-lease')
        command([str(binary), "--start-visible"], "single-instance-activation", timeout=15)
        if json.loads(runtime.read_text())["pid"] != daemon:
            raise RuntimeError("second instance changed daemon generation")
        if portable_archive is not None:
            driver('prepare')
            for index in range(3):
                with (owned / f'core-restart-{index}.log').open('w') as log:
                    subprocess.run([str(binary.parent / 'sidraviad'), 'gui', 'restart', '--owner-pid', str(gui.pid)], env=dict(env, SIDRAVIA_DESKTOP_OWNER_START=owner_start), stdout=subprocess.DEVNULL, stderr=log, check=True, timeout=35)
                driver('verify')
            events.append('packaged-config-and-three-core-restarts')
        # Real shell menu -> Dart exit coordinator -> daemon.stop -> process exit.
        menu_action("打开主界面")
        if desktop_only:
            def window_presented():
                trace = normal_trace.read_text()
                return (re.search(r"org_kde_kwin_server_decoration[#@]\d+\.mode\(1\)", trace)
                        and re.search(r"xdg_toplevel_icon_manager_v1[#@]\d+\.set_icon", trace))
            wait_for(window_presented, "real window decoration and icon submission", timeout=15)
        menu_action("退出")
        wait_clean_exit(gui, 20)
        wait_for(lambda: not runtime.exists(), "normal exit daemon cleanup")
        events.append("release-tray-normal-exit")
        if portable_archive is not None and not desktop_only:
            driver('autostart-enable')
            driver('autostart-disable')
            driver('path-disable')
            moved = package_root.parent / 'moved portable with spaces'
            package_root.rename(moved)
            package_root = moved
            binary = moved / 'sidravia_gui'
            state = moved / 'namespaces' / namespace
            runtime = state / 'runtime.json'
            events.append('whole-portable-directory-relocated')
        if portable_archive is not None and not desktop_only:
            driver('autostart-enable')
            driver('path-enable')
            gui = launch_entry()
            events.append('actual-packaged-xdg-autostart-entry-launch')
        else:
            gui = start_gui()
        wait_for(runtime.exists, "crash GUI daemon ready")
        if portable_archive is not None and not desktop_only:
            driver('verify')
            menu_action('打开主界面')
            events.append('relocated-autostart-owned-tray-ready-and-restored')
            driver('cleanup')
            driver('autostart-disable')
            events.append('portable-config-preferences-restored-after-relocation-and-session-cancelled')

        owner_start = gui_generation(gui.pid)
        start = time.monotonic()
        gui.kill()
        gui.wait(timeout=5)
        wait_for(lambda: not runtime.exists(), "crashed owner bounded cleanup", timeout=10)
        events.append(f"owner-crash-cleanup-{time.monotonic() - start:.3f}s")
        assert_identity_rejected(gui.pid, owner_start, 'bootstrap')
        stopped_owner = subprocess.run(
            [str(binary.parent / 'sidraviad')],
            env=dict(env, SIDRAVIA_DAEMON_MODE='desktop', SIDRAVIA_DESKTOP_OWNER_PID=str(gui.pid),
                     SIDRAVIA_DESKTOP_OWNER_START=owner_start, SIDRAVIA_SKIP_AUTO_LOGIN='1'),
            capture_output=True, text=True, timeout=12)
        if stopped_owner.returncode != 1 or runtime.exists():
            raise RuntimeError('desktop daemon started after the original GUI exited')
        events.append('exited-owner-rejected-by-helper-and-daemon')
        if portable_archive is not None and not desktop_only:
            driver('autostart-daemon')
            headless_attempted = True
            starter = launch_entry()
            if starter.wait(timeout=20) != 0: raise RuntimeError('headless autostart failed')
            wait_for(runtime.exists,'owned headless daemon ready')
            headless_pid = json.loads(runtime.read_text())['pid']
            driver('headless-verify')
            command(['sidraviactl','daemon','status'],'owned-path-headless-status',cwd=owned)
            repeat = launch_entry()
            if repeat.wait(timeout=20) != 0 or json.loads(runtime.read_text())['pid'] != headless_pid:
                raise RuntimeError('repeat headless autostart changed daemon generation')
            driver('autostart-enable')
            driver('headless-verify')
            if json.loads(runtime.read_text())['pid'] != headless_pid:
                raise RuntimeError('registration change stopped or adopted headless daemon')
            driver('autostart-disable')
            command(['sidraviactl','daemon','stop'],'owned-path-headless-stop',cwd=owned)
            wait_for(lambda:not runtime.exists(),'owned headless daemon stopped')
            driver('path-disable')
            events.append('actual-XDG-headless-start-repeat-status-stop-and-mode-switch')
            events.append('owned-path-and-autostart-removed-without-live-owner-takeover')
        if desktop_only:
            # Exercise the actual persisted opt-out and independent owner on the same archive.
            prefs = state / "preferences.json"
            prefs.write_text(json.dumps({
                "schemaVersion": 7, "startBackend": False, "notificationMode": "abnormal",
                "logLevel": "debug", "appearanceMode": "system", "diagnosticsExpanded": False,
                "closeBehavior": "hideToTray", "startHidden": False, "announcementFrequency": "manualOnly",
                "hiddenAnnouncementBehavior": "notify", "lastAutomaticAnnouncementDate": None,
            }))
            gui = start_gui()
            menu_action("退出", ready_label="后台已停止")
            wait_clean_exit(gui, 15)
            if runtime.exists(): raise RuntimeError("opt-out created daemon")
            events.append("offline-GUI-with-start-disabled")
            with (owned / "external-daemon.log").open("w") as log:
                external = subprocess.Popen([str(binary.parent / "sidraviad")], env=env, stdout=log, stderr=log)
            try:
                wait_for(runtime.exists, "independent daemon ready")
                external_pid = json.loads(runtime.read_text())["pid"]
                gui = start_gui()
                menu_action("退出")
                wait_clean_exit(gui, 15)
                if external.poll() is not None or json.loads(runtime.read_text())["pid"] != external_pid:
                    raise RuntimeError("closing GUI stopped external daemon")
                events.append("disabled-autostart-attached-and-preserved-independent-daemon")
            finally:
                external.terminate()
                try: external.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    external.kill()
                    external.wait(timeout=5)
        # These are real compositor responses/requests from only the owned
        # release GUI, not Gtk's decoration property or a client-area screenshot.
        protocol_evidence = []
        # Crash cleanup intentionally permits termination before first paint.
        # Prove decoration/icon delivery requests on the fully ready normal GUI.
        for log in [normal_trace]:
            trace = log.read_text()
            client_ack = re.search(r"org_kde_kwin_server_decoration[#@](\d+)\.mode\(1\)", trace)
            icon_set = re.search(r"xdg_toplevel_icon_manager_v1[#@]\d+\.set_icon\(xdg_toplevel[#@](\d+), xdg_toplevel_icon_v1[#@](\d+)\)", trace)
            if not client_ack or not icon_set:
                raise RuntimeError("missing KWin client-decoration acknowledgement or window-icon submission: " + str(log))
            surface = re.search(r"get_xdg_surface\(new id xdg_surface[#@](\d+), wl_surface[#@](\d+)\)", trace)
            if not surface or not re.search(r"wl_surface[#@]" + surface[2] + r"\.commit\(\)", trace[icon_set.end():]):
                raise RuntimeError("window icon lacks a subsequent native surface commit")
            protocol_evidence.append({"log": str(log), "clientDecorationAcknowledged": True, "windowIconSubmittedAndSurfaceCommitted": True})
        source_after = source_metadata()
        unchanged = all(source_before[key] == source_after[key] for key in ("commit", "status", "source_fingerprint"))
        if not unchanged:
            raise RuntimeError("source changed during native verification; rerun with stable source")
        receipt.update(waylandProtocolEvidence=protocol_evidence, source_unchanged=True, scenarioPassed=True, passed=True)
        return 0
    finally:
        def stop_gui():
            if gui is not None and gui.poll() is None:
                gui.terminate()
                try:
                    gui.wait(timeout=5)
                except (subprocess.TimeoutExpired, RuntimeError):
                    gui.kill()
                    gui.wait(timeout=5)

        def stop_headless():
            if headless_attempted and runtime.exists():
                with (owned / 'headless-finally-stop.log').open('w') as log:
                    subprocess.run([str(binary.parent/'sidraviactl'),'daemon','stop'],env=env,stdout=log,stderr=subprocess.STDOUT,timeout=15,check=True)

        def clear_registration(operation):
            with (owned / (operation+'-finally.log')).open('w') as log:
                subprocess.run([dart,'run','tool/linux_desktop_contract_driver.dart',operation,str(runtime)],cwd=root/'gui',env=env,stdout=log,stderr=subprocess.STDOUT,timeout=30,check=True)

        def join_server():
            worker.join(timeout=3)
            if worker.is_alive():
                raise RuntimeError("fixture server did not finish")

        def remove_business_sandbox():
            try:
                receipt['stages'] = business_progress(owned)
                receipt['lastObservation'] = business_observation(owned)
            finally:
                shutil.rmtree(owned)
                receipt['sandboxRemoved'] = True

        try:
            # Callbacks run in reverse order; every independent resource
            # still gets a cleanup attempt when an earlier callback fails.
            with contextlib.ExitStack() as cleanup:
                if business:
                    cleanup.callback(remove_business_sandbox)
                if server is not None:
                    cleanup.callback(server.server_close)
                    cleanup.callback(join_server)
                    cleanup.callback(server.shutdown)
                if business:
                    if close_business is not None:
                        def release_business_peer():
                            close_business()
                            receipt['udpPortReleased'] = True

                        cleanup.callback(release_business_peer)
                    cleanup.callback(finish_business_processes, owned, namespace, runtime, receipt)
                else:
                    cleanup.callback(wait_for, lambda: not runtime.exists(), "fixture owner cleanup", timeout=10)
                if portable_archive is not None and not desktop_only and 'driver' in locals():
                    cleanup.callback(clear_registration, 'path-disable')
                    cleanup.callback(clear_registration, 'autostart-disable')
                cleanup.callback(stop_headless)
                cleanup.callback(stop_gui)
        except BaseException:
            receipt.update(cleanup="failed", passed=False)
            raise
        else:
            receipt["cleanup"] = "passed"
        finally:
            receipt_path = evidence / "result.json"
            receipt_path.write_text(json.dumps(receipt, indent=2) + "\n")
            if business or receipt["passed"]:
                outcome = 'PASS' if receipt['passed'] else 'FAIL'
                print(f"Linux native fixture {outcome}: {receipt_path}")
