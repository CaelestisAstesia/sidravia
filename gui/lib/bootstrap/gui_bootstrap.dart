import 'dart:convert';

const _bootstrapSchemaVersion = 1;
const _bootstrapFailureCode = 'bootstrap_failed';
const _bootstrapFailureMessage = '图形界面启动失败';

sealed class GuiBootstrap {
  const GuiBootstrap._({
    required this.productVersion,
    required this.buildId,
    required this.daemonPid,
    required this.mode,
    this.logLevel,
  });

  const factory GuiBootstrap({
    required Uri endpoint,
    required String token,
    required String productVersion,
    required String buildId,
    required int daemonPid,
    required String mode,
    String? logLevel,
  }) = ApplicationBootstrap;

  final String productVersion;
  final String buildId;
  final int daemonPid;
  final String mode;
  final String? logLevel;
}

final class ApplicationBootstrap extends GuiBootstrap {
  const ApplicationBootstrap({
    required this.endpoint,
    required this.token,
    required super.productVersion,
    required super.buildId,
    required super.daemonPid,
    required super.mode,
    super.logLevel,
  }) : super._();
  final Uri endpoint;
  final String token;
}

final class WindowsServiceBootstrap extends GuiBootstrap {
  const WindowsServiceBootstrap({
    required super.productVersion,
    required super.buildId,
    required super.daemonPid,
    required this.serviceGeneration,
  }) : super._(mode: 'windows_service');
  final String serviceGeneration;
}

class GuiBootstrapFailure {
  const GuiBootstrapFailure(this.code, this.message);

  final String code;
  final String message;

  static const unsupportedPlatform = GuiBootstrapFailure(
    'unsupported_platform',
    '当前平台不支持启动图形界面',
  );
  static const failed = GuiBootstrapFailure(
    _bootstrapFailureCode,
    _bootstrapFailureMessage,
  );
}

const guiBootstrapFailures = <String, GuiBootstrapFailure>{
  'maintenance_active': GuiBootstrapFailure('maintenance_active', '安装维护正在进行'),
  'multi_session': GuiBootstrapFailure(
    'multi_session',
    '多会话模式正在运行，请使用命令行（sidraviactl）管理',
  ),
  'daemon_stopped': GuiBootstrapFailure('daemon_stopped', '后台已停止'),
  'installation_mismatch': GuiBootstrapFailure(
    'installation_mismatch',
    '正在运行的后台来自另一个安装目录',
  ),
  'invalid_arguments': GuiBootstrapFailure('invalid_arguments', '图形界面启动参数无效'),
  'invalid_client_identity': GuiBootstrapFailure(
    'invalid_client_identity',
    '无法验证启动客户端的身份',
  ),
  'unsupported_platform': GuiBootstrapFailure(
    'unsupported_platform',
    '当前平台不支持启动图形界面',
  ),
  'mode_conflict': GuiBootstrapFailure('mode_conflict', '其他运行模式正在使用后台服务'),
  'incompatible_build': GuiBootstrapFailure(
    'incompatible_build',
    '客户端与后台服务版本不兼容',
  ),
  'startup_unconfirmed': GuiBootstrapFailure(
    'startup_unconfirmed',
    '尚未确认后台服务是否已启动',
  ),
  'bootstrap_failed': GuiBootstrapFailure('bootstrap_failed', '图形界面启动失败'),
  'output_failed': GuiBootstrapFailure('output_failed', '无法输出图形界面启动结果'),
};

GuiBootstrapFailure guiIpcFailure(String code) => switch (code) {
  'ipc_connection_failed' => const GuiBootstrapFailure(
    'ipc_connection_failed',
    '无法连接后台服务，请重试',
  ),
  'ipc_handshake_failed' => const GuiBootstrapFailure(
    'ipc_handshake_failed',
    '后台连接校验失败，请检查客户端与服务版本',
  ),
  'ipc_timeout' => const GuiBootstrapFailure('ipc_timeout', '后台响应超时，请重试'),
  'ipc_disconnected' => const GuiBootstrapFailure(
    'ipc_disconnected',
    '后台连接已中断，请重新连接',
  ),
  'ipc_business_rejected' => const GuiBootstrapFailure(
    'ipc_business_rejected',
    '后台拒绝读取状态，请重试或查看「连接与诊断」',
  ),
  _ => const GuiBootstrapFailure('ipc_protocol_error', '后台响应不兼容，请检查客户端与服务版本'),
};

class GuiBootstrapResult {
  const GuiBootstrapResult.success(this.value) : failure = null;
  const GuiBootstrapResult.failure(this.failure) : value = null;

  final GuiBootstrap? value;
  final GuiBootstrapFailure? failure;

  bool get isSuccess => value != null;
}

abstract interface class GuiBootstrapper {
  Future<GuiBootstrapResult> bootstrap();
}

abstract interface class GuiExplicitStarter {
  Future<GuiBootstrapResult> startExplicitly();
}

abstract interface class GuiManagedBootstrapper {
  Future<GuiBootstrapResult> connectManagedBackend();
}

abstract interface class GuiHeadlessBootstrapper {
  Future<GuiBootstrapResult> connectHeadlessBackend();
}

abstract interface class GuiCoreRestarter {
  Future<GuiBootstrapResult> restartCore(String logLevel);
}

/// Explicit platform boundary for targets that do not yet have a local
/// daemon-launch adapter. Keeping this as a typed bootstrapper lets the
/// application and feature layers remain platform-neutral while a future
/// adapter is added.
class UnsupportedGuiBootstrapper implements GuiBootstrapper {
  const UnsupportedGuiBootstrapper();

  @override
  Future<GuiBootstrapResult> bootstrap() async =>
      const GuiBootstrapResult.failure(GuiBootstrapFailure.unsupportedPlatform);
}

enum ApplicationTransport { webSocket, unix, namedPipe }

GuiBootstrapResult decodeGuiBootstrap(
  String source, {
  ApplicationTransport transport = ApplicationTransport.webSocket,
  bool allowWindowsService = false,
}) {
  try {
    final decoded = jsonDecode(source);
    if (allowWindowsService &&
        decoded is Map<String, dynamic> &&
        decoded['mode'] == 'windows_service') {
      final generation = decoded['serviceGeneration'];
      final version = decoded['productVersion'];
      final build = decoded['buildId'];
      final pid = decoded['daemonPid'];
      if (!_hasExactKeys(decoded, const {
            'schemaVersion',
            'mode',
            'productVersion',
            'buildId',
            'daemonPid',
            'serviceGeneration',
          }) ||
          decoded['schemaVersion'] is! int ||
          decoded['schemaVersion'] != _bootstrapSchemaVersion ||
          version is! String ||
          version.isEmpty ||
          build is! String ||
          build.isEmpty ||
          pid is! int ||
          pid <= 0 ||
          generation is! String ||
          !RegExp(r'^[0-9a-f]{64}$').hasMatch(generation)) {
        return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
      }
      return GuiBootstrapResult.success(
        WindowsServiceBootstrap(
          productVersion: version,
          buildId: build,
          daemonPid: pid,
          serviceGeneration: generation,
        ),
      );
    }
    if (decoded is! Map<String, dynamic> ||
        !_hasExactKeys(decoded, {
          'schemaVersion',
          'endpoint',
          'token',
          'productVersion',
          'buildId',
          'daemonPid',
          'mode',
          if (decoded.containsKey('logLevel')) 'logLevel',
        })) {
      return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
    }
    final schemaVersion = decoded['schemaVersion'];
    final endpointValue = decoded['endpoint'];
    final token = decoded['token'];
    final productVersion = decoded['productVersion'];
    final buildId = decoded['buildId'];
    final daemonPid = decoded['daemonPid'];
    final mode = decoded['mode'];
    final logLevel = decoded['logLevel'];
    if (logLevel != null &&
        !const {'info', 'debug', 'trace'}.contains(logLevel)) {
      return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
    }
    if (schemaVersion != _bootstrapSchemaVersion ||
        endpointValue is! String ||
        token is! String ||
        productVersion is! String ||
        buildId is! String ||
        daemonPid is! int ||
        mode is! String ||
        productVersion.isEmpty ||
        buildId.isEmpty ||
        daemonPid <= 0 ||
        !const {'desktop', 'headless', 'systemd'}.contains(mode) ||
        !RegExp(r'^[0-9a-f]{64}$').hasMatch(token)) {
      return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
    }
    final endpoint = Uri.tryParse(endpointValue);
    if (endpoint == null ||
        endpoint.hasQuery ||
        endpoint.hasFragment ||
        endpoint.userInfo.isNotEmpty) {
      return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
    }
    final localWebSocket =
        transport == ApplicationTransport.webSocket &&
        endpoint.scheme == 'ws' &&
        endpoint.path == '/ipc' &&
        endpoint.port > 0 &&
        endpoint.port <= 65535 &&
        _isLoopback(endpoint.host);
    final localUnixSocket =
        transport == ApplicationTransport.unix &&
        endpoint.scheme == 'unix' &&
        endpoint.host.isEmpty &&
        !endpoint.hasPort &&
        endpoint.path.startsWith('/');
    final localPipe =
        mode != 'systemd' &&
        transport == ApplicationTransport.namedPipe &&
        RegExp(r'^npipe:///[0-9a-f]{64}$').hasMatch(endpointValue);
    if (!localWebSocket && !localUnixSocket && !localPipe) {
      return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
    }
    return GuiBootstrapResult.success(
      GuiBootstrap(
        endpoint: endpoint,
        token: token,
        productVersion: productVersion,
        buildId: buildId,
        daemonPid: daemonPid,
        mode: mode,
        logLevel: logLevel as String?,
      ),
    );
  } on FormatException {
    return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
  }
}

GuiBootstrapFailure decodeGuiBootstrapFailure(String source, int exitCode) {
  try {
    final value = jsonDecode(source);
    if (value is! Map<String, dynamic> ||
        !_hasExactKeys(value, const {'schemaVersion', 'error'}) ||
        value['schemaVersion'] is! int ||
        value['schemaVersion'] != _bootstrapSchemaVersion ||
        value['error'] is! Map<String, dynamic>) {
      return GuiBootstrapFailure.failed;
    }
    final error = value['error'] as Map<String, dynamic>;
    final code = error['code'];
    final message = error['message'];
    if (!_hasExactKeys(error, const {'code', 'message'}) ||
        code is! String ||
        message is! String ||
        message.trim().isEmpty) {
      return GuiBootstrapFailure.failed;
    }
    if (code == 'service_restart_unconfirmed' && exitCode == 17) {
      if (RegExp(
        r'^用户服务日志等级未确认。已保存等级为 (info|debug|trace|未知)，实际运行等级为 (info|debug|trace|未知|后台已停止)。请检查用户服务状态后重试。$',
      ).hasMatch(message)) {
        return GuiBootstrapFailure('service_restart_unconfirmed', message);
      }
    }
    const layoutMessage = '无法确认程序布局，请检查安装是否完整。';
    if (exitCode == 15 &&
        message == layoutMessage &&
        const {
          'layout_missing',
          'layout_invalid',
          'layout_read_failed',
          'layout_conflict',
          'layout_legacy_portable',
        }.contains(code)) {
      return GuiBootstrapFailure(code, layoutMessage);
    }
    // The stable code and exit status identify fixed errors. The GUI owns
    // their presentation, which may differ from the helper's diagnostic text.
    final mapped = guiBootstrapFailures[code];
    if (mapped == null || _exitFor(code) != exitCode) {
      return GuiBootstrapFailure.failed;
    }
    return mapped;
  } on FormatException {
    return GuiBootstrapFailure.failed;
  }
}

int _exitFor(String code) =>
    const {
      'maintenance_active': 20,
      'multi_session': 21,
      'daemon_stopped': 18,
      'installation_mismatch': 19,
      'invalid_arguments': 2,
      'invalid_client_identity': 10,
      'unsupported_platform': 11,
      'mode_conflict': 12,
      'incompatible_build': 13,
      'startup_unconfirmed': 14,
      'bootstrap_failed': 15,
      'output_failed': 16,
    }[code] ??
    -1;

bool _hasExactKeys(Map<String, dynamic> value, Set<String> expected) =>
    value.length == expected.length && value.keys.toSet().containsAll(expected);

bool _isLoopback(String host) => host == '127.0.0.1' || host == '::1';
