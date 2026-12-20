import 'dart:convert';

import '../integration_failure.dart';
import '../update/update_check_process.dart';
import 'installation_manager_stub.dart'
    if (dart.library.io) 'installation_manager_io.dart'
    as platform;

enum IntegrationChange {
  pathEnable,
  pathDisable,
  startGui,
  startDaemon,
  startDisable;

  List<String> get managerArguments => switch (this) {
    pathEnable => const ['path', 'enable'],
    pathDisable => const ['path', 'disable'],
    startGui => const ['autostart', 'set', 'gui'],
    startDaemon => const ['autostart', 'set', 'daemon'],
    startDisable => const ['autostart', 'disable'],
  };
}

class IntegrationStatus {
  const IntegrationStatus({
    required this.pathEnabled,
    required this.autostart,
    required this.guiAvailable,
    this.userPathSupported = true,
    this.daemonAutostartSupported = true,
    this.pathNotice,
    this.autostartNotice,
    this.userService,
    this.serviceChecked = false,
    this.autostartNeedsRepair = false,
  });
  final bool pathEnabled;
  final String autostart;
  final bool guiAvailable;
  final bool userPathSupported, daemonAutostartSupported;
  final String? pathNotice, autostartNotice;
  final UserServiceStatus? userService;
  final bool serviceChecked;
  final bool autostartNeedsRepair;

  factory IntegrationStatus.decode(String text) =>
      IntegrationStatus.fromResponse(decodeManagerEnvelope(text));
  factory IntegrationStatus.fromResponse(
    Map<String, dynamic> response, {
    bool serviceChecked = false,
    UserServiceStatus? userService,
  }) {
    final result = requireIntegrationResponse(
      response,
      requiredCapabilities: const ['user_autostart'],
    );
    final hasUserPath = (result['capabilities'] as List).contains('user_path');
    if (!hasUserPath && userService?.operatorAction != 'install') {
      throw const IntegrationFailure('维护工具版本不兼容。');
    }
    if (result['pathEnabled'] is! bool ||
        result['guiAvailable'] is! bool ||
        !const [
          'disabled',
          'gui',
          'daemon',
          'conflict',
        ].contains(result['autostart'])) {
      throw const IntegrationFailure('维护工具返回了无效状态。');
    }
    return IntegrationStatus(
      serviceChecked: serviceChecked,
      userService: userService,
      userPathSupported: hasUserPath && userService == null,
      pathEnabled: result['pathEnabled'] as bool,
      autostart: result['autostart'] as String,
      guiAvailable: result['guiAvailable'] as bool,
    );
  }
}

Map<String, dynamic> decodeManagerResponse(String text) =>
    requireIntegrationResponse(decodeManagerEnvelope(text));

Map<String, dynamic> decodeManagerEnvelope(String text) {
  final dynamic raw;
  try {
    raw = jsonDecode(text);
  } on Object {
    throw const IntegrationFailure('维护工具返回了无效结果。');
  }
  if (raw is! Map<String, dynamic> ||
      raw['version'] != 1 ||
      raw['ok'] is! bool ||
      raw['code'] is! String) {
    throw const IntegrationFailure('维护工具版本不兼容或结果无效。');
  }
  return raw;
}

Map<String, dynamic> requireIntegrationResponse(
  Map<String, dynamic> raw, {
  List<String> requiredCapabilities = const ['user_path', 'user_autostart'],
}) {
  if (raw['ok'] != true) {
    final message = switch (raw['code']) {
      'scheduled_task_conflict' => '开机自启任务属于其他安装或定义不匹配，请先处理冲突。',
      'autostart_target_missing' => '所选启动程序不存在，请检查安装是否完整。',
      'autostart_conflict' => '自动启动项或后台登记存在冲突，请核对当前状态。',
      'path_link_conflict' => '用户命令路径存在冲突或必要程序缺失，请检查后重试。',
      'unsupported' => '当前平台尚不支持系统集成管理。',
      'layout_missing' ||
      'layout_invalid' ||
      'layout_read_failed' => '无法读取完整的安装信息，请使用原软件包修复安装，或重新解压便携版。',
      'layout_legacy_portable' ||
      'layout_conflict' => '当前目录包含旧版文件或相互冲突的安装记录，请修复安装或将便携版解压到新目录。',
      _ => '系统集成操作失败，请刷新状态后重试。',
    };
    throw IntegrationFailure(message);
  }
  final capabilities = raw['capabilities'];
  if (raw['code'] != 'ok' ||
      capabilities is! List ||
      !requiredCapabilities.every(capabilities.contains)) {
    throw const IntegrationFailure('维护工具版本不兼容。');
  }
  return raw;
}

abstract interface class InstallationManager {
  Future<IntegrationStatus> status();
  Future<void> change(IntegrationChange change);
  Future<void> close();
}

InstallationManager createInstallationManager({
  UpdateCheckProcess? updateCheck,
}) => platform.createManager(updateCheck: updateCheck);

// An installation-managed service that cannot be verified must not expose
// application startup controls as a fallback.
class ServiceStatusFailure extends IntegrationFailure {
  const ServiceStatusFailure(super.message);
}

class UserServiceStatus {
  static const unknown = UserServiceStatus(
    available: false,
    directory: null,
    running: false,
    enabled: false,
    linger: false,
    matchesInstallation: false,
    recoveryPending: false,
    canDiscardReplacement: false,
    recoveryBlocked: false,
    canDiscardDamaged: false,
    registrationKnown: false,
  );

  const UserServiceStatus({
    required this.available,
    required this.directory,
    required this.running,
    required this.enabled,
    required this.linger,
    required this.matchesInstallation,
    required this.recoveryPending,
    required this.canDiscardReplacement,
    required this.recoveryBlocked,
    required this.canDiscardDamaged,
    this.registrationKnown = true,
    this.controlOnly = false,
    this.operatorAction,
    this.startupAction,
  });
  final String? directory;
  final bool available,
      running,
      enabled,
      linger,
      matchesInstallation,
      recoveryPending,
      canDiscardReplacement,
      recoveryBlocked,
      canDiscardDamaged;
  final bool registrationKnown;
  // The installation owns the service. Its operator is managed separately.
  final bool controlOnly;
  final String? operatorAction;
  final String? startupAction;

  bool get canControl =>
      available &&
      matchesInstallation &&
      operatorAction != 'grant' &&
      !recoveryPending &&
      !recoveryBlocked;
}

abstract interface class UserServiceManager {
  Future<UserServiceStatus?> userService(String action);
}

abstract interface class StartupMigration {
  Future<void> migrateStartup();
}
