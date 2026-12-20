import 'dart:io';

import '../integration_failure.dart';
import '../update/package_update_checker.dart';
import '../update/update_check_process.dart';
import '../update/update_check_response.dart';
import '../update/update_release_version.dart';
import 'data_cleanup.dart';
import 'installation_manager.dart';
import 'manager_process.dart';

class WindowsInstallationManager
    implements
        InstallationManager,
        UserServiceManager,
        PackageUpdateChecker,
        DataCleanupManager {
  WindowsInstallationManager(this._updateCheck);

  final UpdateCheckProcess _updateCheck;
  final _managerProcess = ManagerProcess();
  bool _busy = false;
  bool _closed = false;

  @override
  bool get supportsUpdateCheck => !_closed;

  @override
  bool get usesSystemPackageManager => false;

  @override
  Future<PackageUpdate> checkUpdate() async {
    if (_closed) throw const IntegrationFailure('检查更新已取消。');
    final (:code, :output) = await _updateCheck.run(
      _updateExecutable('sidraviamanager.exe'),
    );
    if (_closed) throw const IntegrationFailure('检查更新已取消。');
    if (output.isEmpty) {
      throw const IntegrationFailure('无法运行更新检查，请检查安装是否完整。');
    }
    try {
      return decodeUpdateCheckResponse(code, output);
    } on IntegrationFailure {
      rethrow;
    } on Object {
      throw const IntegrationFailure('无法检查更新，请检查安装是否完整。');
    }
  }

  String _updateExecutable(String name) =>
      File(Platform.resolvedExecutable).parent.uri.resolve(name).toFilePath();

  @override
  Future<void> installUpdate(String candidateId) {
    if (_closed) throw const IntegrationFailure('更新操作已取消。');
    return _updateCheck.install(
      executable: _updateExecutable('sidraviaupdater.exe'),
      candidateId: candidateId,
    );
  }

  @override
  Future<void> openReleasePage(String version) async {
    const failure = IntegrationFailure('无法打开浏览器。');
    if (_closed) throw failure;
    final url = releasePageUrl(version);
    if (url == null) throw failure;
    try {
      final result = await Process.run('cmd.exe', ['/c', 'start', '', url]);
      if (result.exitCode != 0) throw failure;
    } on ProcessException {
      throw failure;
    }
  }

  @override
  Future<IntegrationStatus> status() async {
    final service = await userService('status');
    if (service?.controlOnly != true) {
      return IntegrationStatus.fromResponse(
        await _run(const ['status']),
        serviceChecked: true,
        userService: service,
      );
    }
    // Service startup follows SCM policy, independent of the user login task.
    return IntegrationStatus(
      pathEnabled: false,
      autostart: 'disabled',
      guiAvailable: true,
      userPathSupported: false,
      daemonAutostartSupported: false,
      userService: service,
    );
  }

  @override
  Future<UserServiceStatus?> userService(String action) async {
    final startup = action == 'automatic' || action == 'manual';
    if (startup ||
        action == 'install' ||
        action == 'grant' ||
        action == 'revoke') {
      return _exclusive(() async {
        final before = await userService('status');
        if (before?.available != true ||
            (startup ? before?.startupAction : before?.operatorAction) !=
                action) {
          throw const ServiceStatusFailure('后台服务状态已变化，请重新读取。');
        }
        final result = await _managerProcess.run(
          _updateExecutable('sidraviamanager.exe'),
          [
            'service',
            'operator',
            action == 'install' ? 'grant' : action,
            '--interactive',
          ],
          timeout: const Duration(minutes: 5),
        );
        final change = startup ? '启动方式变更' : '权限变更';
        if (result.code == 3) throw IntegrationFailure('已取消$change。');
        if (result.code != 0) {
          throw IntegrationFailure('$change失败，请使用管理员本人账户确认。');
        }
        final current = await userService('status');
        final confirmed =
            current != null &&
            switch (action) {
              'install' || 'grant' => current.canControl,
              'revoke' => current.operatorAction == 'install',
              _ =>
                current.canControl &&
                    current.enabled == (action == 'automatic'),
            };
        if (!confirmed) throw ServiceStatusFailure('无法确认$change，请重新读取。');
        return current;
      });
    }
    if (!const {'status', 'start', 'stop'}.contains(action)) {
      throw const IntegrationFailure('此安装不支持该后台操作。');
    }
    final args = ['service', action];
    // Status is read independently by the controller and settings. A read
    // must not cancel or displace a foreground maintenance operation.
    final result = action == 'status' ? await _invoke(args) : await _run(args);
    if (action == 'status' &&
        result['ok'] == false &&
        result['code'] == 'unsupported') {
      return null;
    }
    return decodeMachineService(
      result,
      File(Platform.resolvedExecutable).parent.path,
      action,
    );
  }

  @override
  Future<void> change(IntegrationChange change) async {
    final service = await userService('status');
    if (service?.controlOnly == true ||
        (service != null &&
            (change == IntegrationChange.pathEnable ||
                change == IntegrationChange.pathDisable))) {
      throw const IntegrationFailure('此安装不支持用户集成操作。');
    }
    requireIntegrationResponse(
      await _run(change.managerArguments),
      requiredCapabilities: switch (change) {
        IntegrationChange.pathEnable ||
        IntegrationChange.pathDisable => const ['user_path'],
        _ => const ['user_autostart'],
      },
    );
  }

  Future<Map<String, dynamic>> _invoke(List<String> args) async {
    if (_closed) throw const IntegrationFailure('维护操作已取消。');
    final (:code, :output) = await _managerProcess.run(
      _updateExecutable('sidraviamanager.exe'),
      args,
      timeout: const Duration(seconds: 45),
    );
    final value = decodeManagerEnvelope(output);
    if (value['ok'] != (code == 0)) {
      throw const IntegrationFailure('维护工具退出状态与结果不一致。');
    }
    return value;
  }

  Future<Map<String, dynamic>> _run(List<String> args) =>
      _exclusive(() => _invoke(args));

  Future<T> _exclusive<T>(Future<T> Function() operation) async {
    if (_busy || _closed) throw const IntegrationFailure('维护操作正在进行或已取消。');
    _busy = true;
    try {
      return await operation();
    } finally {
      _busy = false;
    }
  }

  @override
  Future<DataCleanupPreview?> previewCleanup() async =>
      DataCleanupPreview.decode(await _run(const ['cleanup', 'status']));

  @override
  Future<void> applyCleanup(String confirmation) async {
    requireCleanupSuccess(
      await _run(['cleanup', 'apply', '--confirm', confirmation]),
    );
  }

  @override
  Future<void> close() async {
    _closed = true;
    await Future.wait<void>([_managerProcess.close(), _updateCheck.cancel()]);
  }
}

UserServiceStatus decodeMachineService(
  Map<String, dynamic> result,
  String directory,
  String action,
) {
  if (result['ok'] != true || result['code'] != 'ok') {
    throw ServiceStatusFailure(
      result['code'] == 'service_access_denied'
          ? '当前用户无权管理此后台服务。'
          : '无法确认后台服务状态，请重新读取。',
    );
  }
  final state = result['userService'];
  final pid = result['daemonPid'];
  const invalid = ServiceStatusFailure('维护工具返回了无效的后台服务状态。');
  if (state is! Map<String, dynamic>) throw invalid;
  final operatorAction = state['operatorAction'];
  final application = operatorAction == 'install';
  final startupAction = state['startupAction'];
  final enabled = state['enabled'];
  if (state['supported'] is! bool ||
      (!application && state['supported'] != true) ||
      enabled is! bool ||
      (enabled && operatorAction != null) ||
      (startupAction != null &&
          (action != 'status' ||
              state['running'] != false ||
              state['registered'] != true ||
              startupAction != (enabled ? 'manual' : 'automatic'))) ||
      state['registrationKnown'] != true ||
      state['registered'] != (!application && operatorAction != 'grant') ||
      (operatorAction != null &&
          (action != 'status' ||
              state['running'] != false ||
              (!application &&
                  operatorAction != 'grant' &&
                  operatorAction != 'revoke'))) ||
      state['directory'] is! String ||
      (state['directory'] as String).toLowerCase() != directory.toLowerCase() ||
      state['running'] is! bool ||
      (state['running'] == true
          ? pid is! int || pid <= 0 || action == 'stop'
          : pid != null || action == 'start')) {
    throw invalid;
  }
  return UserServiceStatus(
    available: state['supported'] as bool,
    directory: application ? null : directory,
    running: state['running'] as bool,
    enabled: enabled,
    linger: false,
    matchesInstallation: !application,
    recoveryPending: false,
    canDiscardReplacement: false,
    recoveryBlocked: false,
    canDiscardDamaged: false,
    controlOnly: !application,
    operatorAction: operatorAction as String?,
    startupAction: startupAction as String?,
  );
}
