"""Verify stock Linux GUI package installation and exit on a private X server."""
from contextlib import contextmanager
from pathlib import Path
import json
import os
import platform
import select
import stat
import subprocess
import sys
import time

from functional_linux_packages import require, sha256

VERSION = '0.7.0-alpha.1'
BUILD = 'c84f7b812d968dd7f9ec1eb0b6fbba1bf770b589'
USER = 'packagegui'
HOME = Path('/home') / USER
CONFIG = HOME / '.config' / 'Sidravia'
RUNTIME = HOME / '.cache' / 'Sidravia' / 'runtime.json'
PAYLOAD = Path('/fixture')
ACCOUNT = ['runuser', '-u', USER, '--']
EXPECTED = {
    ('amd64', 'rpm'): ('x86_64', '6a32644fee1b2da20b21f548c5f9d898f99d4a0a145f4ca35925776ff2a21a64',
                       '5794a2daed3f5ab55ae05d8b8c011527a6014afde9b2025bba42e29efec6616b'),
    ('amd64', 'deb'): ('amd64', '2a437388dc9ff164b769f5234a110fbcb796b590b37fefa72aee4abc6f4a654f',
                       '9619acb255bf6b1f3478e781f1fdd0fbb9085c3ad7c7d146b1a83f3e1e8bea49'),
    ('arm64', 'rpm'): ('aarch64', 'e71f3f7db41c4b6cb02e13e6dc88093acfaf163caaa33de6ec3fb3d2c789dc31',
                       '0e71d78d5460e1905e7876e87094dff34f6df1d99c3d33af294b888bc3272b6b'),
    ('arm64', 'deb'): ('arm64', 'df1261b21fdf4e65ddf1ec23db151b8fb4537189855d79808bdae967aff9ff6b',
                       '5c3e45436b3cd65f1403f8b1b06114a363ef46b0b9c06d6f2f503c5c413047f6'),
}


def command(*argv, expected=0, timeout=35, env=None):
    result = subprocess.run(argv, capture_output=True, text=True, timeout=timeout, env=env)
    if expected is not None:
        require(result.returncode == expected,
                f'{argv[0]}_exit_{result.returncode}: {result.stderr.strip()[-700:]}')
    return result


def candidate(directory, arch, kind):
    expected_arch, digest, producer_hash = EXPECTED[(arch, kind)]
    (artifact,) = directory.glob(f'*.{kind}')
    producer = artifact.with_name(artifact.name + '.json')
    require(sha256(artifact) == digest and sha256(producer) == producer_hash, 'packaged_input_sha256_mismatch')
    report = json.loads(producer.read_bytes())
    require((report['version'], report['source']['commit'], report['source']['dirty'], report['source_unchanged'],
             report['architecture'], report['kind'], report['sha256'], report['package']) ==
            (VERSION, BUILD, False, True, expected_arch, 'gui', digest, artifact.name), 'packaged_input_identity_mismatch')
    return artifact, producer_hash, report


def package_index(kind):
    query = (['rpm', '-q', '--qf', '%{VERSION}-%{RELEASE}', 'sidravia'] if kind == 'rpm' else
             ['dpkg-query', '-W', '-f=${db:Status-Abbrev} ${Version}', 'sidravia'])
    result = command(*query, expected=None)
    require(result.returncode in (0, 1), 'package_index_query_failed')
    return result.stdout.strip() if result.returncode == 0 else None


def verify_installed(report, root=Path('/')):
    owned = []
    for name, entry in report['files'].items():
        path = root / name.lstrip('/')
        if entry.get('link'):
            require(os.readlink(path) == entry['link'], f'installed_link_mismatch:{name}')
        elif entry.get('digest') or entry.get('sha256'):
            require(sha256(path) == (entry.get('digest') or entry['sha256']), f'installed_file_mismatch:{name}')
        else:
            require(path.is_dir(), f'installed_directory_missing:{name}')
            continue
        require(stat.S_IMODE(path.lstat().st_mode) == stat.S_IMODE(entry['mode']), f'installed_mode_mismatch:{name}')
        owned.append(path)
    return owned


def wait_for(action, reason, *, timeout=35):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = action()
        if result:
            return result
        time.sleep(.2)
    raise RuntimeError(reason)


@contextmanager
def child(argv, log, *, env=None, pass_fds=(), cwd=None):
    with log.open('wb') as sink, subprocess.Popen(argv, env=env, pass_fds=pass_fds, cwd=cwd,
                                                    stdout=sink, stderr=subprocess.STDOUT) as process:
        try:
            yield process
        finally:
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=5)


def window_for(pid, env):
    listing = command('wmctrl', '-lp', expected=None, env=env)
    if listing.returncode:
        return None
    for line in listing.stdout.splitlines():
        parts = line.split(maxsplit=4)
        if len(parts) == 5 and parts[2] == str(pid) and 'Sidravia' in parts[4]:
            window = command('xwininfo', '-id', parts[0], env=env).stdout
            if 'Map State: IsViewable' in window:
                return parts[0]
    return None


@contextmanager
def private_display():
    require(os.getuid() != 0 and Path.home() == HOME, 'gui_requires_disposable_ordinary_guest_user')
    env = dict(os.environ, GDK_BACKEND='x11', XDG_SESSION_TYPE='x11', LIBGL_ALWAYS_SOFTWARE='1',
               GSETTINGS_BACKEND='memory', NO_AT_BRIDGE='1', XDG_RUNTIME_DIR=str(HOME / 'run'))
    (HOME / 'run').mkdir(mode=0o700)
    require(not env.get('DISPLAY') and not env.get('WAYLAND_DISPLAY') and not env.get('XAUTHORITY'),
            'unexpected_display_in_guest')
    read_fd, write_fd = os.pipe()
    try:
        with child(['Xvfb', '-displayfd', str(write_fd), '-screen', '0', '1280x800x24', '-nolisten', 'tcp'],
                   HOME / 'xvfb.log', env=env, pass_fds=(write_fd,)) as xvfb:
            require(select.select([read_fd], [], [], 12)[0], 'private_xvfb_did_not_publish_display')
            display = os.read(read_fd, 32).decode('ascii').strip()
            require(display.isdecimal() and xvfb.poll() is None
                    and Path(f'/tmp/.X11-unix/X{display}').is_socket(), 'invalid_private_xvfb_display')
            env['DISPLAY'] = f':{display}'
            with child(['openbox', '--sm-disable'], HOME / 'openbox.log', env=env) as wm:
                def ewmh():
                    info = command('xprop', '-root', '_NET_SUPPORTING_WM_CHECK', expected=None, env=env)
                    return wm.poll() is None and info.returncode == 0 and 'window id #' in info.stdout
                wait_for(ewmh, 'private_window_manager_not_ready', timeout=12)
                yield env
    finally:
        os.close(read_fd)
        os.close(write_fd)


def check_desktop(kind, *, portable_root=None):
    product_root = portable_root or Path('/usr/lib64' if kind == 'rpm' else '/usr/lib') / 'sidravia'
    launch_path = (portable_root or Path('/usr/bin')) / 'sidravia_gui'
    ctl_path = (portable_root or Path('/usr/bin')) / 'sidraviactl'
    runtime = portable_root / 'runtime' / 'runtime.json' if portable_root else RUNTIME
    with private_display() as env:
        with child([str(launch_path), '--skip-auto-login', '--start-visible'], HOME / 'gui.log',
                   env=env, cwd=portable_root) as gui:
            def launched():
                require(gui.poll() is None, 'installed_gui_exited_before_window')
                return window_for(gui.pid, env)
            window = wait_for(launched, 'installed_gui_window_not_viewable', timeout=45)
            wait_for(runtime.is_file, 'gui_daemon_missing')
            info = json.loads(runtime.read_bytes())
            require((info['productVersion'], info['buildId']) == (VERSION, BUILD), 'installed_daemon_identity_mismatch')
            require(Path(f'/proc/{gui.pid}/exe').resolve(strict=True) == product_root / 'sidravia_gui'
                    and Path(f'/proc/{info["pid"]}/exe').resolve(strict=True) == product_root / 'sidraviad',
                    'installed_runtime_executable_mismatch')
            status = command(str(ctl_path), 'daemon', 'status', env=env).stdout
            require(all(token in status for token in ('desktop', VERSION, BUILD, str(info['pid']))),
                    'installed_gui_ipc_identity_mismatch')
            handle = os.pidfd_open(info['pid'])
            try:
                command('wmctrl', '-i', '-c', window, env=env)
                exit_code = gui.wait(timeout=20)
                daemon_exit = bool(select.select([handle], [], [], 14 if exit_code == 0 else 3)[0])
                runtime_present = runtime.exists()
                require(exit_code == 0,
                        f'installed_gui_normal_exit_failed: exit={exit_code}, daemonExited={daemon_exit}, runtimePresent={runtime_present}')
                require(daemon_exit and not runtime_present, 'owned_daemon_not_stopped')
            finally:
                os.close(handle)
            return {'windowViewable': True, 'launchPath': str(launch_path), 'version': VERSION,
                    'buildId': BUILD, 'mode': 'desktop', 'daemonPid': info['pid'],
                    'ordinaryUser': True, 'nativeWindowClose': 'wmctrl', 'guiExitCode': exit_code, 'daemonExited': True}


def verify_guest_isolation(arch, host_pid, host_net):
    require((arch, platform.machine()) in (('amd64', 'x86_64'), ('arm64', 'aarch64')),
            'native_runner_architecture_mismatch')
    require(os.readlink('/proc/self/ns/pid') != host_pid and os.readlink('/proc/self/ns/net') != host_net,
            'guest_namespace_isolation_missing')
    require(not any(line.split()[1] == '00000000' for line in Path('/proc/net/route').read_text().splitlines()[1:]),
            'guest_external_default_route_present')
    return {'pidNamespace': 'private', 'networkNamespace': 'private', 'defaultRoute': False,
            'windowSystem': 'Xvfb', 'inheritsHostDisplay': False}


def check_package(arch, kind, host_pid, host_net, report):
    report['isolation'] = verify_guest_isolation(arch, host_pid, host_net)
    artifact, producer_sha, source = candidate(PAYLOAD, arch, kind)
    package_id = (source['debianVersion'] if kind == 'deb' else
                  command('rpm', '-qp', '--qf', '%{VERSION}-%{RELEASE}', artifact.as_posix()).stdout)
    report['input'] = {'package': artifact.name, 'sha256': source['sha256'], 'producerSha256': producer_sha,
                       'version': VERSION, 'buildId': BUILD, 'packageVersion': package_id}
    require(package_index(kind) is None, 'fixture_package_was_already_installed')
    command('useradd', '-m', USER)
    command(*ACCOUNT, 'mkdir', '-p', str(CONFIG))
    command(*ACCOUNT, 'sh', '-c', 'printf "owned synthetic user fixture\n" > "$1"', 'fixture', str(CONFIG / 'marker.txt'))
    apt = ['apt', '-y', '-o', 'Acquire::Retries=0', '-o', 'Acquire::http::Timeout=3',
           '-o', 'Acquire::https::Timeout=3']
    install = (['dnf', '-y', '--disable-repo=*', '--setopt=tsflags=', '--nogpgcheck', 'install'] if kind == 'rpm' else
               [*apt, 'install'])
    remove = (['dnf', '-y', '--disable-repo=*', 'remove'] if kind == 'rpm' else [*apt, 'purge'])
    try:
        command(*install, str(artifact), timeout=75)
        require(package_index(kind) == (package_id if kind == 'rpm' else f'ii  {package_id}'),
                'installed_package_index_version_mismatch')
        owned = verify_installed(source)
        report['installedOwnedFiles'] = len(owned)
        # The bus file has no activation directories. The GUI can only reach its own private session bus.
        output = command(*ACCOUNT, 'dbus-run-session', '--config-file=/fixture/bus.conf', '--',
                         'python3', '/fixture/check.py', 'desktop', kind, timeout=130).stdout
        report['native'] = json.loads(output)
        before = {path.name: sha256(path) for path in CONFIG.iterdir() if path.is_file()}
        require('marker.txt' in before, 'fixture_user_data_missing_before_uninstall')
        command(*remove, 'sidravia', timeout=65)
        require(package_index(kind) is None, 'package_left_registration_after_uninstall')
        require(not any(path.exists() or path.is_symlink() for path in owned), 'uninstall_left_owned_files')
        require({path.name: sha256(path) for path in CONFIG.iterdir() if path.is_file()} == before,
                'uninstall_changed_user_data')
        report['uninstalled'] = {'ownedPathsRemoved': len(owned), 'preservedUserFiles': len(before)}
    finally:
        for name in ('xvfb', 'openbox', 'gui'):
            log = HOME / (name + '.log')
            if log.is_file():
                Path('/evidence', log.name).write_bytes(log.read_bytes()[-16000:])


if __name__ == '__main__':
    if sys.argv[1] == 'desktop':
        print(json.dumps(check_desktop(sys.argv[2])))
    else:
        result = {'status': 'failed', 'architecture': platform.machine(), 'version': VERSION, 'buildId': BUILD}
        try:
            check_package(*sys.argv[1:], result)
            result['status'] = 'passed'
        except Exception as exc:
            result['reason'] = str(exc)
            raise
        finally:
            Path('/evidence/report.json').write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')
