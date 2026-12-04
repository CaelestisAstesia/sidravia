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
import uuid

from functional_linux_packages import require, sha256

VERSION = '0.7.0-alpha.1'
OLD_VERSION = '0.6.0-alpha.1'
OLD_BUILD = '3f50b0ee653c921454d890f70cd9dd058ac826d5'
CONFIG_ID = 'offline-upgrade-fixture'
CONFIG_NAME = 'Offline GUI package upgrade fixture'
BUILD = '95653c2e0b0d2549ff71cae18ee1998705825811'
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

LEGACY = {
    ('amd64', 'rpm'): ('sidravia-0.6.0-alpha.1-1.x86_64.rpm',
                       '4aba49f4ed86c508338d2ff783b2a63d36d43ff09d6a882365aacfa0bc845519'),
    ('amd64', 'deb'): ('sidravia_0.6.0-alpha.1-1_amd64.deb',
                       'da1c4811fe49d3799628daf3321c68f85b9e6585c54457d2af235ddd39539437'),
    ('arm64', 'rpm'): ('sidravia-0.6.0-alpha.1-1.aarch64.rpm',
                       'e4bb00c317c53501107e2b1493c4cb41a7b422e5d2fbd4be1be6d8d9bd2dd202'),
    ('arm64', 'deb'): ('sidravia_0.6.0-alpha.1-1_arm64.deb',
                       'b8ed9af764252a9680cb63ef69b5d543f7952f9cdfe6aa0091489b9f3e77bf93'),
}


def command(*argv, expected=0, timeout=35, env=None, password=None):
    result = subprocess.run(argv, capture_output=True, text=True, timeout=timeout, env=env, input=password)
    if expected is not None:
        diagnostic = '' if password is not None else result.stderr.strip()[-700:]
        require(result.returncode == expected, f'{argv[0]}_exit_{result.returncode}: {diagnostic}')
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


def package_release(kind, artifact):
    query = (['rpm', '-qp', '--qf', '%{VERSION}-%{RELEASE}', str(artifact)] if kind == 'rpm' else
             ['dpkg-deb', '-f', str(artifact), 'Version'])
    return command(*query).stdout.strip()


def installed_index(kind, version):
    return version if kind == 'rpm' else f'ii  {version}'


def installed_ctl_receipt(version, build):
    version_result = json.loads(command(*ACCOUNT, 'sidraviactl', 'update', 'version').stdout)
    require(version_result['ok'] and version_result['result']['productVersion'] == version
            and version_result['result']['buildId'] == build, 'installed_ctl_build_identity_mismatch')


def connection_fixture(*, create=False):
    command(*ACCOUNT, 'sidraviactl', 'daemon', 'start')
    try:
        if create:
            command(*ACCOUNT, 'sidraviactl', 'config', 'create', '--id', CONFIG_ID, '--name', CONFIG_NAME,
                    '--profile', 'jlu', '--username', 'offline-upgrade-account', '--password-stdin',
                    '--password-storage', 'plaintext', '--allow-insecure-storage',
                    password='fixture-only-' + uuid.uuid4().hex + '\n')
        result = command(*ACCOUNT, 'sidraviactl', 'config', 'show', CONFIG_ID)
        require(CONFIG_NAME in result.stdout, 'legacy_configuration_not_readable')
    finally:
        command(*ACCOUNT, 'sidraviactl', 'daemon', 'stop')
    require(not RUNTIME.exists(), 'fixture_headless_daemon_not_stopped')


def user_data():
    return {path.relative_to(CONFIG).as_posix(): sha256(path) for path in CONFIG.rglob('*') if path.is_file()}


def install_legacy(arch, kind, install, report):
    name, digest = LEGACY[(arch, kind)]
    legacy = PAYLOAD / 'legacy' / name
    require(sha256(legacy) == digest, 'published_legacy_gui_package_sha256_mismatch')
    package_version = package_release(kind, legacy)
    command(*install, str(legacy), timeout=75)
    require(package_index(kind) == installed_index(kind, package_version), 'legacy_gui_package_index_mismatch')
    require(Path('/usr/bin/sidravia_gui').is_file(), 'legacy_gui_executable_missing')
    installed_ctl_receipt(OLD_VERSION, OLD_BUILD)
    connection_fixture(create=True)
    original = user_data()
    require('configurations-v5.json' in original, 'legacy_ctl_did_not_create_original_configuration')
    report['upgradeSource'] = {'version': OLD_VERSION, 'buildId': OLD_BUILD, 'package': name,
                               'sha256': digest, 'packageVersion': package_version,
                               'configurationSha256': original['configurations-v5.json']}
    return original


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
def child(argv, log, *, env=None, pass_fds=()):
    with log.open('wb') as sink, subprocess.Popen(argv, env=env, pass_fds=pass_fds,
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


def check_desktop(kind):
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
                with child(['/usr/bin/sidravia_gui', '--skip-auto-login', '--start-visible'], HOME / 'gui.log', env=env) as gui:
                    def launched():
                        require(gui.poll() is None, 'installed_gui_exited_before_window')
                        return window_for(gui.pid, env)
                    window = wait_for(launched, 'installed_gui_window_not_viewable', timeout=45)
                    wait_for(RUNTIME.is_file, 'installed_gui_daemon_missing')
                    info = json.loads(RUNTIME.read_bytes())
                    home = Path('/usr/lib64' if kind == 'rpm' else '/usr/lib') / 'sidravia'
                    require((info['productVersion'], info['buildId']) == (VERSION, BUILD), 'installed_daemon_identity_mismatch')
                    require(Path(f'/proc/{gui.pid}/exe').resolve(strict=True) == home / 'sidravia_gui'
                            and Path(f'/proc/{info["pid"]}/exe').resolve(strict=True) == home / 'sidraviad',
                            'installed_runtime_executable_mismatch')
                    status = command('sidraviactl', 'daemon', 'status', env=env).stdout
                    require(all(token in status for token in ('desktop', VERSION, BUILD, str(info['pid']))),
                            'installed_gui_ipc_identity_mismatch')
                    handle = os.pidfd_open(info['pid'])
                    try:
                        command('wmctrl', '-i', '-c', window, env=env)
                        require(gui.wait(timeout=20) == 0, 'installed_gui_normal_exit_failed')
                        require(select.select([handle], [], [], 14)[0] and not RUNTIME.exists(), 'owned_daemon_not_stopped')
                    finally:
                        os.close(handle)
                    return {'windowViewable': True, 'launchPath': '/usr/bin/sidravia_gui', 'version': VERSION,
                            'buildId': BUILD, 'mode': 'desktop', 'daemonPid': info['pid'],
                            'ordinaryUser': True, 'nativeWindowClose': 'wmctrl', 'daemonExited': True}
    finally:
        os.close(read_fd)
        os.close(write_fd)


def check_package(arch, kind, host_pid, host_net, report, *, legacy_upgrade=False):
    require((arch, platform.machine()) in (('amd64', 'x86_64'), ('arm64', 'aarch64')),
            'native_runner_architecture_mismatch')
    require(os.readlink('/proc/self/ns/pid') != host_pid and os.readlink('/proc/self/ns/net') != host_net,
            'guest_namespace_isolation_missing')
    require(not any(line.split()[1] == '00000000' for line in Path('/proc/net/route').read_text().splitlines()[1:]),
            'guest_external_default_route_present')
    report['isolation'] = {'pidNamespace': 'private', 'networkNamespace': 'private', 'defaultRoute': False,
                           'windowSystem': 'Xvfb', 'inheritsHostDisplay': False}
    artifact, producer_sha, source = candidate(PAYLOAD, arch, kind)
    package_id = package_release(kind, artifact)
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
        if legacy_upgrade:
            original = install_legacy(arch, kind, install, report)
        target = [*install[:-1], 'upgrade'] if kind == 'rpm' and legacy_upgrade else install
        command(*target, str(artifact), timeout=75)
        require(package_index(kind) == installed_index(kind, package_id), 'installed_package_index_version_mismatch')
        if legacy_upgrade:
            installed_ctl_receipt(VERSION, BUILD)
            connection_fixture()
            after_upgrade = user_data()
            require(all(after_upgrade.get(name) == digest for name, digest in original.items()),
                    'upgrade_modified_original_user_configuration')
            report['upgrade'] = {'configurationReadable': True, 'originalUserFilesPreserved': len(original),
                                 'configurationSha256AfterUpgrade': after_upgrade['configurations-v5.json']}
        owned = verify_installed(source)
        report['installedOwnedFiles'] = len(owned)
        # The bus file has no activation directories. The GUI can only reach its own private session bus.
        output = command(*ACCOUNT, 'dbus-run-session', '--config-file=/fixture/bus.conf', '--',
                         'python3', '/fixture/check.py', 'desktop', kind, timeout=130).stdout
        report['native'] = json.loads(output)
        before = user_data()
        require('marker.txt' in before, 'fixture_user_data_missing_before_uninstall')
        command(*remove, 'sidravia', timeout=65)
        require(package_index(kind) is None, 'package_left_registration_after_uninstall')
        require(not any(path.exists() or path.is_symlink() for path in owned), 'uninstall_left_owned_files')
        after_uninstall = user_data()
        require(after_uninstall == before, 'uninstall_changed_user_data')
        if legacy_upgrade:
            require(all(after_uninstall.get(name) == digest for name, digest in original.items()),
                    'original_user_configuration_changed_before_uninstall_completed')
            report['upgrade']['configurationSha256AfterUninstall'] = after_uninstall['configurations-v5.json']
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
            arch, kind, host_pid, host_net, *flow = sys.argv[1:]
            require(flow in ([], ['--upgrade-from-public-0.6']), 'unknown_linux_gui_package_flow')
            check_package(arch, kind, host_pid, host_net, result, legacy_upgrade=bool(flow))
            result['status'] = 'passed'
        except Exception as exc:
            result['reason'] = str(exc)
            raise
        finally:
            Path('/evidence/report.json').write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')
