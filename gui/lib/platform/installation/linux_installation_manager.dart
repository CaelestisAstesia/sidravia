import 'dart:async';
import 'dart:convert';
import 'dart:io';

import '../integration_failure.dart';
import '../paths/product_namespace.dart';
import '../update/package_update_checker.dart';
import '../update/update_check_process.dart';
import '../update/update_check_response.dart';
import '../update/update_release_version.dart';
import 'installation_manager.dart';

/// Adapts the Linux management commands to the settings page.
class LinuxInstallationManager
    implements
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
      throw const IntegrationFailure('正在处理后台或自启设置，请稍后重试。');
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
      final result = await Process.run(
        _manager,
        [
          'service',
          action,
          if (action == 'takeover' || action == 'release')
            '--interrupt-session',
          if (action == 'release') ...['--owner-pid', '$pid'],
          if (action == 'discard' || action == 'discard-damaged') '--yes',
        ],
        environment: environment,
        includeParentEnvironment: false,
      );
      if (result.exitCode != 0 && action != 'status') {
        throw const IntegrationFailure('后台服务操作失败，请检查实际状态。');
      }
      final envelope = jsonDecode(result.stdout as String);
      final value =
          envelope is Map<String, dynamic> &&
              envelope['version'] == 1 &&
              envelope['ok'] == (result.exitCode == 0)
          ? envelope['userService']
          : null;
      if (value is! Map<String, dynamic>) {
        if (action == 'status') return UserServiceStatus.unknown;
        throw const IntegrationFailure('无法取得用户服务状态。');
      }
      return _decodeService(value, commandSucceeded: result.exitCode == 0);
    } on IntegrationFailure {
      rethrow;
    } on Object {
      if (action == 'status') return UserServiceStatus.unknown;
      throw const IntegrationFailure('无法取得用户服务状态。');
    }
  }

  String get _namespace => environment['SIDRAVIA_NAMESPACE'] ?? '';
  String _normalRoot(String path) => File.fromUri(
    Directory(path).absolute.uri.normalizePath().resolve('__path_anchor__'),
  ).parent.path;
  String get _directory => _normalRoot(File(executable).parent.path);
  String get _manager => '$_directory/sidraviamanager';
  String? get _packageManager {
    for (final manager in const ['rpm', 'deb']) {
      final marker = 'sidravia-$manager-v1\n';
      final path = '$_directory/sidravia.$manager';
      if (FileSystemEntity.typeSync(path, followLinks: false) ==
              FileSystemEntityType.file &&
          File(path).lengthSync() == marker.length &&
          File(path).readAsStringSync() == marker) {
        return manager;
      }
    }
    return null;
  }

  @override
  bool get supportsUpdateCheck {
    try {
      // The sibling CTL resolves the installation-specific update policy.
      return !_closed && File('$_directory/sidraviactl').existsSync();
    } on FileSystemException {
      return false;
    }
  }

  @override
  bool get usesSystemPackageManager {
    try {
      return _packageManager != null;
    } on FileSystemException {
      return false;
    }
  }

  @override
  Future<PackageUpdate> checkUpdate() async {
    _checkOpen();
    if (!supportsUpdateCheck) {
      throw const IntegrationFailure('当前无法检查更新。');
    }
    try {
      final (:code, :output) = await _updateCheck.run(
        '$_directory/sidraviactl',
        environment: environment,
      );
      if (_closed) throw const IntegrationFailure('检查更新已取消。');
      if (output.isEmpty) {
        throw const IntegrationFailure('无法运行更新检查，请检查安装状态后重试。');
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
    throw IntegrationFailure(
      usesSystemPackageManager ? '请使用系统包管理器更新。' : '便携版请从发行页下载新版，并解包到新目录。',
    );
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
    try {
      final result = await Process.run(
        _manager,
        args,
        environment: environment,
        includeParentEnvironment: false,
      );
      final value = decodeManagerResponse(
        result.stdout as String,
        requiredCapabilities: const ['user_autostart'],
      );
      if (result.exitCode != 0) {
        throw const IntegrationFailure('系统集成操作失败，请刷新状态后重试。');
      }
      return value;
    } on IntegrationFailure {
      rethrow;
    } on Object {
      throw const IntegrationFailure('无法取得 Linux 系统集成结果。');
    }
  }

  @override
  Future<IntegrationStatus> status() async {
    _checkOpen();
    await _startupWork;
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
        'path_link_conflict' => '用户命令名存在冲突，未接管其他安装；关闭只移除本安装的链接。',
        'path_links_incomplete' => '命令登记不完整，请关闭后重新启用。',
        'path_missing' =>
          '通过 ~/.local/bin 登记命令；该目录不在当前 PATH 中，请重新登录或按所用 shell 配置 PATH。',
        'path_shadowed' => '通过 ~/.local/bin 登记命令；当前 PATH 前方有同名程序，终端可能优先运行其他安装。',
        'path_read_failed' => '无法读取用户命令目录，未确认登记状态。',
        _ => '在 ~/.local/bin 登记本安装的命令；关闭只移除对应链接。',
      },
      autostartNotice: service?.registrationKnown == false
          ? '无法确认后台管理方式，请检查高级排障或重新读取。'
          : mode == 'conflict'
          ? '自启项或后台登记存在冲突。'
          : result['managementMode'] == 'service'
          ? 'systemd 启动后台。选用图形界面时，登录桌面后也会打开界面。'
          : daemonAvailable
          ? '登录桌面会话后启动；仅后台模式没有托盘，可通过 CTL 停止。'
          : '包内 CTL 不存在或不可执行，无法设置仅后台自启。',
    );
  }

  @override
  Future<void> change(IntegrationChange change) =>
      _withManagementWork(() async {
        final args = switch (change) {
          IntegrationChange.pathEnable => const ['path', 'enable'],
          IntegrationChange.pathDisable => const ['path', 'disable'],
          IntegrationChange.startGui => const ['autostart', 'set', 'gui'],
          IntegrationChange.startDaemon => const ['autostart', 'set', 'daemon'],
          IntegrationChange.startDisable => const ['autostart', 'disable'],
        };
        await _runIntegration(args);
      });

  @override
  Future<void> close() async {
    _closed = true;
    await _updateCheck.cancel();
    await _startupWork;
  }
}
