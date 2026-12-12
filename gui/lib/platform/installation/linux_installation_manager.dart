import 'dart:async';
import 'dart:io';

import '../integration_failure.dart';
import '../paths/product_namespace.dart';
import '../update/package_update_checker.dart';
import '../update/update_check_process.dart';
import '../update/update_check_response.dart';
import '../update/update_release_version.dart';
import 'data_cleanup.dart';
import 'installation_manager.dart';
import 'manager_process.dart';

/// Adapts the Linux management commands to the settings page.
class LinuxInstallationManager
    implements
        DataCleanupManager,
        InstallationManager,
        UserServiceManager,
        StartupMigration,
        PackageUpdateChecker {
  LinuxInstallationManager({
    required this.executable,
    required this.environment,
    UpdateCheckProcess? updateCheck,
  }) : _updateCheck = updateCheck ?? UpdateCheckProcess();
  final String executable;
  final Map<String, String> environment;
  final UpdateCheckProcess _updateCheck;
  final _managerProcess = ManagerProcess();
  bool _closed = false;
  Future<void>? _startupWork;

  @override
  Future<UserServiceStatus?> userService(String action) {
    _checkOpen();
    if (action == 'status') return _runService(action);
    return _withManagementWork(() => _runService(action));
  }

  @override
  Future<void> migrateStartup() => _withManagementWork(() async {
    if (!File(_manager).existsSync()) return;
    await _runIntegration(const ['autostart', 'reconcile']);
  });

  Future<T> _withManagementWork<T>(Future<T> Function() action) async {
    _checkOpen();
    if (_startupWork != null) {
      throw const IntegrationFailure('正在处理后台或自动启动设置，请稍后重试。');
    }
    final completion = Completer<void>();
    _startupWork = completion.future;
    try {
      return await action();
    } finally {
      _startupWork = null;
      completion.complete();
    }
  }

  Future<UserServiceStatus?> _runService(String action) async {
    if (_namespace.isNotEmpty) return null;
    try {
      final result = await _invokeManager([
        'service',
        action,
        if (action == 'takeover' || action == 'release') '--interrupt-session',
        if (action == 'release') ...['--owner-pid', '$pid'],
        if (action == 'discard' || action == 'discard-damaged') '--yes',
      ]);
      final succeeded = result['ok'] == true;
      if (!succeeded && action != 'status') {
        throw const IntegrationFailure('后台服务操作失败，请检查实际状态。');
      }
      final value = result['userService'];
      if (value is! Map<String, dynamic>) {
        if (action == 'status') return UserServiceStatus.unknown;
        throw const IntegrationFailure('无法读取用户服务状态。');
      }
      return _decodeService(value, commandSucceeded: succeeded);
    } on IntegrationFailure {
      rethrow;
    } on Object {
      if (action == 'status') return UserServiceStatus.unknown;
      throw const IntegrationFailure('无法读取用户服务状态。');
    }
  }

  String get _namespace => environment['SIDRAVIA_NAMESPACE'] ?? '';
  String _normalRoot(String path) => File.fromUri(
    Directory(path).absolute.uri.normalizePath().resolve('__path_anchor__'),
  ).parent.path;
  String get _directory => _normalRoot(File(executable).parent.path);
  String get _manager => '$_directory/sidraviamanager';
  String? _updateMethod;

  @override
  bool get supportsUpdateCheck {
    try {
      // The sibling CTL resolves the installation-specific update policy.
      return !_closed &&
          (_updateMethod == 'system' || _updateMethod == 'manual');
    } on FileSystemException {
      return false;
    }
  }

  @override
  bool get usesSystemPackageManager => _updateMethod == 'system';

  @override
  Future<PackageUpdate> checkUpdate() async {
    _checkOpen();
    if (!supportsUpdateCheck) {
      throw const IntegrationFailure('当前无法检查更新。');
    }
    try {
      final (:code, :output) = await _updateCheck.run(
        '$_directory/sidraviamanager',
        environment: environment,
      );
      if (_closed) throw const IntegrationFailure('检查更新已取消。');
      if (output.isEmpty) {
        throw const IntegrationFailure('无法启动更新检查，请检查安装状态后重试。');
      }
      return decodeUpdateCheckResponse(code, output);
    } on IntegrationFailure {
      rethrow;
    } on Object {
      throw const IntegrationFailure('无法运行更新检查，请检查安装是否完整。');
    }
  }

  @override
  Future<void> installUpdate(String candidateId) {
    _checkOpen();
    throw IntegrationFailure(switch (_updateMethod) {
      'system' => '请使用系统包管理器更新。',
      'manual' => '请从发布页下载新版便携包，并解压到新目录。',
      _ => '无法确认当前程序布局，请检查安装是否完整。',
    });
  }

  @override
  Future<void> openReleasePage(String version) async {
    _checkOpen();
    const failure = IntegrationFailure('无法打开浏览器。');
    final url = releasePageUrl(version);
    if (url == null) throw failure;
    try {
      final result = await Process.run(
        '/usr/bin/xdg-open',
        [url],
        environment: environment,
        includeParentEnvironment: false,
      );
      if (result.exitCode != 0) throw failure;
    } on ProcessException {
      throw failure;
    }
  }

  void _checkOpen() {
    if (_closed) throw const IntegrationFailure('系统集成操作已取消。');
    if (validateProductNamespace(_namespace) == null ||
        !File(executable).isAbsolute) {
      throw const IntegrationFailure('启动路径或命名空间无效。');
    }
  }

  UserServiceStatus _decodeService(
    Map<String, dynamic> value, {
    required bool commandSucceeded,
  }) {
    final available = commandSucceeded && value['supported'] == true;
    final directory = value['registered'] == true
        ? value['directory'] as String
        : null;
    return UserServiceStatus(
      available: available,
      directory: directory,
      running: value['running'] as bool,
      enabled: value['enabled'] as bool,
      linger: value['linger'] as bool,
      matchesInstallation: directory == _directory,
      recoveryPending: value['recoveryPending'] == true,
      recoveryBlocked: value['recoveryBlocked'] == true,
      canDiscardDamaged: value['canDiscardDamaged'] == true,
      canDiscardReplacement: value['canDiscardReplacement'] == true,
      registrationKnown: available || value['registrationKnown'] == true,
    );
  }

  Future<Map<String, dynamic>> _runIntegration(List<String> args) async {
    final result = requireIntegrationResponse(
      await _invokeManager(args),
      requiredCapabilities: const ['user_autostart'],
    );
    final installation = result['installation'];
    final method = installation is Map<String, dynamic>
        ? installation['updateMethod']
        : null;
    _updateMethod = method is String ? method : null;
    return result;
  }

  Future<Map<String, dynamic>> _invokeManager(List<String> args) async {
    final (:code, :output) = await _managerProcess.run(
      _manager,
      args,
      environment: environment,
      // The service switch may run for 75 seconds before attempting recovery.
      timeout: const Duration(seconds: 135),
      terminationGrace: const Duration(seconds: 60),
    );
    final value = decodeManagerEnvelope(output);
    if (value['ok'] != (code == 0)) {
      throw const IntegrationFailure('维护工具退出状态与结果不一致。');
    }
    return value;
  }

  @override
  Future<IntegrationStatus> status() async {
    _checkOpen();
    await _startupWork;
    _updateMethod = null;
    final result = await _runIntegration(const ['status']);
    final serviceData = result['userService'];
    final service = serviceData is Map<String, dynamic>
        ? _decodeService(serviceData, commandSucceeded: true)
        : null;
    final mode = result['autostart'];
    if (!const {'disabled', 'gui', 'daemon', 'conflict'}.contains(mode) ||
        result['guiAvailable'] is! bool ||
        result['pathEnabled'] is! bool) {
      throw const IntegrationFailure('维护工具返回了无效状态。');
    }
    final daemonAvailable = result['daemonAutostartSupported'] == true;
    return IntegrationStatus(
      autostart: mode as String,
      pathEnabled: result['pathEnabled'] as bool,
      guiAvailable: result['guiAvailable'] as bool,
      userPathSupported: (result['capabilities'] as List).contains('user_path'),
      daemonAutostartSupported: daemonAvailable,
      userService: service,
      autostartNeedsRepair: result['autostartNeedsRepair'] == true,
      pathNotice: switch (result['pathNotice']) {
        'path_system_package' => '命令由系统软件包安装到 /usr/bin，请使用系统包管理器维护。',
        'path_link_conflict' => '用户命令名称冲突，未接管其他安装。关闭此选项只会移除当前安装的链接。',
        'path_links_incomplete' => '命令登记不完整，请关闭后重新启用。',
        'path_missing' =>
          '通过 ~/.local/bin 登记命令；该目录不在当前 PATH 中，请重新登录或按所用 shell 配置 PATH。',
        'path_shadowed' => '通过 ~/.local/bin 登记命令；当前 PATH 前方有同名程序，终端可能优先运行其他安装。',
        'path_read_failed' => '无法读取用户命令目录，未确认登记状态。',
        _ => '在 ~/.local/bin 登记本安装的命令；关闭只移除对应链接。',
      },
      autostartNotice: service?.registrationKnown == false
          ? '无法确认后台管理方式，请查看「高级排障」或重新读取。'
          : mode == 'conflict'
          ? '自动启动项或后台登记存在冲突。'
          : result['managementMode'] == 'service'
          ? 'systemd 启动后台。选用图形界面时，登录桌面后也会打开界面。'
          : daemonAvailable
          ? '登录桌面后启动。仅启动后台时不显示托盘图标，可用 sidraviactl 停止后台。'
          : '安装包中的 sidraviactl 不存在或无法执行，无法设置仅启动后台。',
    );
  }

  @override
  Future<void> change(IntegrationChange change) =>
      _withManagementWork(() async {
        await _runIntegration(change.managerArguments);
      });

  @override
  Future<DataCleanupPreview?> previewCleanup() async =>
      DataCleanupPreview.decode(await _runCleanup(const ['cleanup', 'status']));

  @override
  Future<void> applyCleanup(String confirmation) async {
    requireCleanupSuccess(
      await _runCleanup(['cleanup', 'apply', '--confirm', confirmation]),
    );
  }

  Future<Map<String, dynamic>> _runCleanup(List<String> args) =>
      _withManagementWork(() => _invokeManager(args));

  @override
  Future<void> close() async {
    _closed = true;
    await Future.wait<void>([
      _managerProcess.close(),
      _updateCheck.cancel(),
      ?_startupWork,
    ]);
  }
}
