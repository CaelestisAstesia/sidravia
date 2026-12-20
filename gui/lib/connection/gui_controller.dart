import 'package:sidravia_gui/business/business_controller.dart';
import 'package:sidravia_gui/connection/presentation/connection_clock.dart';
import 'package:sidravia_gui/connection/operations/gui_operation.dart';
import 'package:sidravia_gui/connection/presentation/connection_presentation.dart';
import 'package:sidravia_gui/connection/state/gui_connection_state.dart';
import 'package:sidravia_gui/connection/state/gui_snapshot.dart';
import 'package:sidravia_gui/connection/operations/gui_network_binding.dart';

import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:sidravia_gui/connection/state/gui_capabilities.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';
import 'package:sidravia_gui/ipc/service_status.dart';
import 'package:sidravia_gui/ipc/state_models.dart';
import 'package:sidravia_gui/ipc/state_subscription.dart';
import 'package:sidravia_gui/platform/installation/installation_manager.dart';

// Retain the controller entrypoint's public lifecycle type for tool clients.
export 'state/gui_connection_state.dart';

part 'lifecycle/gui_maintenance_poll.dart';
part 'lifecycle/gui_state_subscription.dart';

typedef IpcConnector = Future<SidraviaIpcClient> Function(
  GuiBootstrap bootstrap,
);

class GuiController extends ChangeNotifier {
  GuiController({
    required this.bootstrapper,
    this.portable = false,
    required this.connector,
    this.pollDelay = const Duration(seconds: 3),
    this.stopTimeout = const Duration(seconds: 4),
    this.reconnectDelay = const Duration(seconds: 1),
    ConnectionClock? presentationClock,
  }) : presentationClock = presentationClock ?? ConnectionClock();

  final GuiBootstrapper bootstrapper;
  final bool portable;
  final IpcConnector connector;
  final Duration pollDelay;
  final Duration stopTimeout;
  final Duration reconnectDelay;
  StateSubscription? _subscription;
  StreamSubscription<StateEvent>? _events;
  Future<void>? _releasing;
  Future<void>? _closed;
  int _retryAttempt = 0;
  bool _exitRequested = false;
  Timer? _maintenanceTimer;
  bool _maintenanceFrozen = false;
  String? _maintenanceOperation;
  String? _maintenanceCommitDispatched;
  Future<({bool accepted, bool visible})> Function(MaintenanceStatus status)?
  onMaintenancePrepare;
  Future<void> Function()? onMaintenanceCommit;
  bool get maintenanceFrozen => _maintenanceFrozen;

  SidraviaIpcClient? _client;
  Timer? _timer;
  Future<void>? _transition;
  bool _userBusy = false;
  GuiConnectionActionKind? _pendingConnection;
  GuiConnectionActionKind? get pendingConnection => _pendingConnection;
  bool get managingService => _userServiceAction != null;
  UserServiceManager? _userService;
  UserServiceStatus? _userServiceStatus;
  Future<bool>? _userServiceAction;
  int _userServiceRevision = 0;
  bool _machineService = false;
  UserServiceStatus? get machineService =>
      _machineService ? _userServiceStatus ?? UserServiceStatus.unknown : null;
  bool _firstOpen = true;
  bool _managedReconnect = false;
  bool _explicitStart = false;
  bool get _localStopped =>
      _failure?.code == 'daemon_stopped' &&
      !_machineService &&
      !attachedToHeadless &&
      !_managedBackendStopped &&
      bootstrapper is GuiExplicitStarter;
  bool _disposed = false;
  int _generation = 0;
  GuiConnectionState _state = GuiConnectionState.bootstrapping;
  GuiBootstrapFailure? _failure;
  GuiSnapshot? _snapshot;
  String? _notice;
  bool _multiNoticeDismissed = false;
  String? _daemonIdentity;
  WindowsServiceBootstrap? _serviceIdentity;
  BigInt? _dismissedIssueRevision;
  DaemonIssues? _issues;

  List<String> get legacyAutoLoginConflictIds =>
      _state == GuiConnectionState.ready
      ? _issues?.autoLoginConflict ?? const []
      : const [];

  String? get _issueNotice {
    if (_failure?.code == 'multi_session') {
      return _multiNoticeDismissed ? null : _failure!.message;
    }
    final issues = _issues;
    if (_state != GuiConnectionState.ready ||
        issues == null ||
        _dismissedIssueRevision == issues.revision) {
      return null;
    }
    if (legacyAutoLoginConflictIds.isNotEmpty) {
      return '旧版中有多份配置启用了自动登录。请选择一份配置，再开启自动登录';
    }
    final credential = issues.startupCredentialCode;
    return credential == null
        ? null
        : _guidance(GuiOperation.connection, credential, '无法访问保存的密码');
  }

  String? _outdatedSessionId;

  bool get sessionNeedsReset =>
      _snapshot?.sessions.any(
        (s) => s.cleanupRequired || s.id == _outdatedSessionId,
      ) ==
      true;

  int get connectionGeneration => _generation;
  GuiConnectionState get state => _state;
  GuiBootstrapFailure? get failure => _failure;
  GuiSnapshot? get snapshot => _snapshot;
  String? get notice => _notice;
  // Owned here, including an injected clock; disposed with the controller.
  final ConnectionClock presentationClock;
  final business = BusinessController();
  bool _presentationVisible = true;
  bool _businessViewVisible = true;
  void setBusinessViewVisible(bool visible) {
    _businessViewVisible = visible;
    _updateBusiness();
  }

  void _updateBusiness() {
    business.update(
      connection: _client,
      client: _serviceIdentity == null && _client is SidraviaBusinessClient
          ? _client as SidraviaBusinessClient
          : null,
      session: capabilities.retainedSession,
      visible:
          _presentationVisible &&
          _businessViewVisible &&
          !_exitRequested &&
          _state == GuiConnectionState.ready,
    );
  }

  void setPresentationVisible(bool visible) {
    if (visible && !_presentationVisible) unawaited(refreshMachineService());
    _presentationVisible = visible;
    presentationClock.update(
      connectionPresentation.establishedAt,
      active: visible,
    );
    _updateBusiness();
  }

  void dismissNotice(String message) {
    if (_disposed) return;
    if (_notice == message) {
      _notice = null;
    } else if (_issueNotice != message) {
      return;
    }
    if (_issueNotice == message) {
      if (_failure?.code == 'multi_session') {
        _multiNoticeDismissed = true;
      } else {
        _dismissedIssueRevision = _issues!.revision;
      }
    }
    _notify();
  }

  bool get busy =>
      _userBusy || _userServiceAction != null || _maintenanceFrozen;
  bool get _managedBackendStopped =>
      _userServiceStatus?.canControl == true && !_userServiceStatus!.running;
  bool get _pauseServiceReconnect =>
      _userServiceStatus?.controlOnly == true &&
      (_managedBackendStopped || _userServiceStatus?.operatorAction == 'grant');
  GuiCapabilities get capabilities => GuiCapabilities(
    state: _state,
    snapshot: _snapshot,
    busy: busy,
    outdatedSessionId: _outdatedSessionId,
  );

  ConnectionPresentation get connectionPresentation =>
      ConnectionPresentation.project(
        capabilities,
        sessionNeedsReset: sessionNeedsReset,
        supportsVersionedStart: supportsVersionedStart,
        generation: _generation,
        managedBackendStopped: _managedBackendStopped || _localStopped,
        needsServiceGrant: _userServiceStatus?.operatorAction == 'grant',
        headlessBackendStopped:
            attachedToHeadless && _failure?.code == 'daemon_stopped',
        notice: notice ?? _issueNotice,
        suppressStatusHint:
            _multiNoticeDismissed &&
            (_failure == null || _failure?.code == 'multi_session'),
        now: presentationClock.now,
      );

  Future<bool> performConnectionAction(GuiConnectionAction action) {
    if (action.kind == GuiConnectionActionKind.retryIpc) return _retryAction();
    if (action.kind == GuiConnectionActionKind.startManagedBackend) {
      if (_localStopped && !busy && !_disposed && !_exitRequested) {
        _explicitStart = true;
        return _retryAction();
      }
      if (!_managedBackendStopped ||
          (state != GuiConnectionState.failed &&
              state != GuiConnectionState.stale)) {
        return Future.value(false);
      }
      return performManagedServiceAction('start');
    }
    if (!const {
      GuiConnectionActionKind.start,
      GuiConnectionActionKind.reconnect,
      GuiConnectionActionKind.stop,
    }.contains(action.kind)) {
      return Future.value(false);
    }
    final id = action.targetId;
    if (id == null) return Future.value(false);
    return _mutate(
      (client, allow) => switch (action.kind) {
        GuiConnectionActionKind.start => switch ((
          client,
          action.configurationVersion,
        )) {
          (SidraviaOverrideClient versioned, final String version)
              when version.isNotEmpty =>
            versioned.startConfigurationVersion(id, version),
          _ => client.sessionStartConfiguration(id),
        },
        GuiConnectionActionKind.reconnect => client.sessionRestart(id),
        GuiConnectionActionKind.stop => client.sessionStop(id),
        _ => throw StateError('Non-mutation connection action'),
      },
      connection: action.kind,
      allowed: (_) {
        final p = connectionPresentation;
        return (p.primaryEnabled && action.matches(p.primaryAction)) ||
            (p.secondaryEnabled && action.matches(p.secondaryAction));
      },
    );
  }

  void bindUserService(UserServiceManager manager) {
    _userService = manager;
    unawaited(refreshUserService());
  }

  Future<void> refreshMachineService() async {
    if (!_machineService || busy || _firstOpen) return;
    await refreshUserService(observeRunning: true);
  }

  Future<void> refreshUserService({bool observeRunning = false}) async {
    final manager = _userService;
    if (manager == null || _disposed || _exitRequested) return;
    final revision = ++_userServiceRevision;
    UserServiceStatus? status;
    var denied = false;
    try {
      status = await manager.userService('status');
    } on ServiceStatusFailure {
      denied = true;
    } on Object {
      // Unknown state must not authorize a startup.
    }
    if (_disposed || _exitRequested || revision != _userServiceRevision) return;
    // A failed pipe observation may have skipped its retry while the last
    // SCM snapshot was stopped. Recover only on the edge, never on every read.
    final resumeObservation =
        _pauseServiceReconnect && _state == GuiConnectionState.failed;
    if (status?.operatorAction == 'install') {
      _machineService = false;
      _managedReconnect = false;
    } else {
      _machineService |= denied || status?.controlOnly == true;
    }
    _userServiceStatus = status;
    // A retained pipe must not keep authorizing actions after loss of SCM access.
    final client = _client;
    if (_serviceIdentity != null &&
        client != null &&
        (status?.running != true || status?.canControl != true)) {
      _snapshot = null;
      await _invalidate(_generation, client, GuiBootstrapFailure.failed);
      return;
    }
    // The SCM read may complete after bootstrap has scheduled a retry.
    if (_pauseServiceReconnect) {
      _timer?.cancel();
      _timer = null;
    }
    if (status?.canControl == true) _managedReconnect = true;
    if ((observeRunning || resumeObservation) &&
        status?.controlOnly == true &&
        status!.canControl &&
        status.running &&
        _client == null &&
        !_firstOpen &&
        !busy &&
        _transition == null &&
        !_coreRestartFailed) {
      // Managed bootstrap is observe-only. Never use explicit startup here.
      await start();
      return;
    }
    _notify();
  }

  Future<void> refreshManagedMode(String? action) async {
    await refreshUserService(observeRunning: action == null);
    if (action == 'release' && _hasNoManagedRegistration) {
      _managedReconnect = false;
    }
    if (action == 'revoke' && _userServiceStatus?.operatorAction == 'install') {
      _explicitStart = true;
    }
    if (action == 'takeover' || action == 'release' || action == 'revoke') {
      await retry();
    }
  }

  bool get _hasNoManagedRegistration => switch (_userServiceStatus) {
    UserServiceStatus(
      registrationKnown: true,
      directory: null,
      recoveryPending: false,
      recoveryBlocked: false,
    ) =>
      true,
    _ => false,
  };

  Future<bool> performManagedServiceAction(String action) {
    final manager = _userService;
    if (manager == null ||
        busy ||
        _disposed ||
        _exitRequested ||
        !const {'start', 'stop', 'restart', 'install'}.contains(action)) {
      return Future.value(false);
    }
    final work = _changeManagedService(manager, action);
    _userServiceAction = work;
    _notify();
    return work;
  }

  Future<bool> _changeManagedService(
    UserServiceManager manager,
    String action,
  ) async {
    var restoreApplication = false;
    try {
      final actual = await manager.userService('status');
      if (action == 'install') {
        if (_disposed ||
            _exitRequested ||
            actual?.operatorAction != 'install' ||
            actual?.available != true ||
            attachedToHeadless) {
          return false;
        }
        final client = _client;
        if (client != null) {
          if (!ownsDesktopBackend || client is! SidraviaDesktopClient) {
            return false;
          }
          _timer?.cancel();
          ++_generation;
          restoreApplication = true;
          try {
            await client.daemonStop().timeout(stopTimeout);
          } finally {
            await _releaseResources();
            _snapshot = null;
          }
        }
        if (_disposed || _exitRequested) return false;
        final result = await manager.userService(action);
        return result?.controlOnly == true && result?.canControl == true;
      }
      if (_disposed ||
          _exitRequested ||
          actual?.canControl != true ||
          (actual?.controlOnly == true && action == 'restart') ||
          actual!.running == (action == 'start')) {
        _notice = '后台状态已变化，请检查当前状态。';
        return false;
      }
      final result = await manager.userService(action);
      if (result?.controlOnly == true) {
        ++_userServiceRevision;
        _userServiceStatus = result;
      }
      _managedReconnect = true;
      await _transition;
      if (_disposed || _exitRequested) return false;
      _coreRestartFailed = false;
      await start();
      if (action == 'stop') return true;
      if (state != GuiConnectionState.ready) {
        _notice = '后台操作已完成，但主界面尚未连接到后台。';
        return false;
      }
      return true;
    } on Object {
      _notice = '后台操作失败，请检查当前状态。';
      return false;
    } finally {
      _userServiceAction = null;
      await refreshUserService();
      if (action == 'install' &&
          !_disposed &&
          !_exitRequested &&
          _client == null) {
        if (restoreApplication &&
            _userServiceStatus?.operatorAction == 'install') {
          _explicitStart = true;
        }
        await retry();
      }
      _notify();
    }
  }

  Future<bool> _retryAction() async {
    if (busy ||
        (state != GuiConnectionState.failed &&
            state != GuiConnectionState.stale)) {
      return false;
    }
    if (_hasNoManagedRegistration) _managedReconnect = false;
    await retry();
    return state == GuiConnectionState.ready;
  }

  Future<void> start() {
    if (_coreRestartFailed && !_disposed && !_exitRequested) {
      return restartCore(_restartLevel).then((_) {});
    }
    if (_exitRequested || _disposed) return Future<void>.value();
    final current = _transition;
    if (current != null) return current;
    _userBusy = true;
    return _transition = _start();
  }

  Future<void> retry() => start();
  bool _coreRestartFailed = false;
  String _restartLevel = "debug";
  String? _restoreConfiguration;
  String? get runningLogLevel => snapshot?.daemon.logLevel;
  String? _backendMode;
  bool get _serviceManaged => _backendMode == 'systemd';
  bool get attachedToHeadless => _backendMode == 'headless';
  bool get ownsDesktopBackend => _backendMode == 'desktop';
  bool get usesSystemdLogs =>
      _serviceManaged ||
      (_userServiceStatus?.canControl == true &&
          !_userServiceStatus!.controlOnly);

  bool get supportsCoreRestart =>
      !_machineService && bootstrapper is GuiCoreRestarter;
  bool get canRestartCore =>
      supportsCoreRestart &&
      !attachedToHeadless &&
      !busy &&
      !_disposed &&
      !_exitRequested &&
      (state == GuiConnectionState.ready || _coreRestartFailed) &&
      (snapshot?.sessions.length ?? 0) <= 1;

  Future<bool> restartCore(String level) async {
    if (!canRestartCore || !const {'info', 'debug', 'trace'}.contains(level)) {
      return false;
    }
    final current = _transition;
    if (current != null) await current;
    if (!canRestartCore || _transition != null) return false;
    if (!_coreRestartFailed) {
      final sessions = snapshot?.sessions ?? [];
      final session = sessions.isEmpty ? null : sessions.single;
      final maintain =
          session?.intent == SessionIntent.maintainAuthentication &&
          session?.state != SessionState.stopping &&
          session?.state != SessionState.suspended;
      _restoreConfiguration = maintain && !usesSystemdLogs
          ? session?.configurationId
          : null;
      if (maintain &&
          !usesSystemdLogs &&
          (_restoreConfiguration == null ||
              !snapshot!.configurations.any(
                (c) => c.id == _restoreConfiguration,
              ))) {
        _notice = '无法确认原连接配置，核心尚未重启。';
        _notify();
        return false;
      }
    }
    _restartLevel = level;
    _userBusy = true;
    _transition = _restartCore(level);
    _notify();
    await _transition;
    return !_coreRestartFailed;
  }

  Future<void> _restartCore(String level) async {
    final generation = ++_generation;
    _timer?.cancel();
    _timer = null;
    _coreRestartFailed = true;
    _notice = null;
    try {
      await _releaseResources();
      if (!_canContinue(generation)) return;
      _state = GuiConnectionState.stale;
      final boot = await (bootstrapper as GuiCoreRestarter).restartCore(level);
      if (!_canContinue(generation)) return;
      if (!boot.isSuccess) {
        _setFailure(boot.failure!);
        _notice = boot.failure!.code == 'service_restart_unconfirmed'
            ? boot.failure!.message
            : '核心重启失败，请检查状态后重试。';
        return;
      }
      // The core launch committed. Subsequent failures belong to IPC or
      // connection restoration, so retry must not issue another restart.
      _coreRestartFailed = false;
      final restore = _restoreConfiguration;
      _restoreConfiguration = null;
      final bootstrap = boot.value;
      if (bootstrap is! ApplicationBootstrap) {
        throw const IpcTransportException('ipc_handshake_failed');
      }
      final client = await connector(bootstrap);
      if (!_canContinue(generation)) {
        await _closeQuietly(client);
        return;
      }
      _backendMode = bootstrap.mode;
      _attach(client, bootstrap);
      await _refresh(generation, client);
      if (!_canContinue(generation) || _state != GuiConnectionState.ready) {
        return;
      }
      if (restore != null && !_serviceManaged) {
        try {
          await client.sessionStartConfiguration(restore);
        } on IpcRequestFailure catch (error) {
          if (_canUseClient(generation, client)) {
            _notice =
                '核心已重启，但未能恢复原连接：${_guidance(GuiOperation.connection, error.code, '请手动连接。')}';
          }
          return;
        } on Object catch (error) {
          await _invalidate(generation, client, error);
          return;
        }
        if (!_canContinue(generation)) return;
        await _refresh(generation, client);
      }
      if (_state != GuiConnectionState.ready) return;
      _notice = '核心已重启。';
    } on Object catch (error) {
      if (_current(generation)) {
        _failure = _ipcFailure(error);
        _notice = _coreRestartFailed
            ? '核心重启失败：${_failure!.message}'
            : '核心已重启，但通信暂不可用：${_failure!.message}';
        _state = GuiConnectionState.failed;
      }
    } finally {
      if (_generation == generation) {
        _transition = null;
        _userBusy = false;
        if (_coreRestartFailed) {
          _timer?.cancel();
          _timer = null;
          await _releaseResources();
        } else if (_client == null) {
          _scheduleReconnect();
        }
      }
      _notify();
    }
  }

  bool get supportsVersionedStart => _client is SidraviaOverrideClient;
  bool get supportsOverrideEditing =>
      _serviceIdentity == null && _client is SidraviaOverrideClient;

  Future<ConfigurationOverride?> readConfigurationOverride(
    String id, {
    String? expectedDocument,
  }) => _readOverride(
    (client) =>
        client.configurationOverride(id, expectedDocument: expectedDocument),
    allowed: (caps) => !caps.busy && caps.editableTarget(id) != null,
  );

  Future<OverrideValidation?> validateConfigurationOverride(
    String profile,
    String document,
  ) => _readOverride((client) => client.validateOverride(profile, document));

  Future<T?> _readOverride<T>(
    Future<T> Function(SidraviaOverrideClient) read, {
    bool Function(GuiCapabilities)? allowed,
  }) async {
    if (!supportsOverrideEditing) return null;
    T? result;
    final ok = await _mutate((client, _) async {
      return result = await read(client as SidraviaOverrideClient);
    }, allowed: allowed);
    return ok ? result : null;
  }

  Future<bool> saveConfigurationEdit(
    Map<String, Object?> fields, {
    required bool creating,
    required void Function(ConfigurationSummary) onSaved,
    required void Function(GuiMutationResult) onResult,
    required InsecureStorageConfirmation onInsecureStorageConfirmation,
  }) => _mutate(
    (client, allow) async {
      final result = await (client as SidraviaOverrideClient)
          .saveConfigurationEdit(
            fields,
            creating: creating,
            allowInsecureStorage: allow,
          );
      onSaved(result);
      return result;
    },
    changedConfigurationId: fields['configurationId'] as String?,
    operation: creating
        ? GuiOperation.createConfiguration
        : fields['password'] != null
        ? GuiOperation.updatePassword
        : GuiOperation.updateConfiguration,
    onResult: onResult,
    onInsecureStorageConfirmation: onInsecureStorageConfirmation,
    allowed: (caps) =>
        supportsOverrideEditing &&
        (creating
            ? caps.canCreate
            : !caps.busy &&
                  fields['expectedVersion'] != null &&
                  caps
                          .editableTarget(fields['configurationId']! as String)
                          ?.version ==
                      fields['expectedVersion']),
  );

  void reportPasswordStorageFallback() {
    if (_disposed || _exitRequested) return;
    const message = '系统密钥环不可用，密码已用明文保存在权限受限的配置文件中。';
    _notice = _notice == null ? message : '$_notice $message';
    _notify();
  }

  bool canConnectSelectedConfiguration(
    ConfigurationSummary target, {
    required int generation,
  }) {
    final caps = capabilities;
    final current = caps.editableTarget(target.id);
    return generation == _generation &&
        supportsVersionedStart &&
        target.version?.isNotEmpty == true &&
        current?.version == target.version &&
        caps.canStartConfiguration(current!) &&
        !sessionNeedsReset;
  }

  Future<bool> connectSelectedConfiguration(
    ConfigurationSummary target, {
    required int generation,
  }) async {
    final ok = await _mutate(
      (client, _) => (client as SidraviaOverrideClient)
          .startConfigurationVersion(target.id, target.version!),
      connection: GuiConnectionActionKind.chooseConfiguration,
      allowed: (_) =>
          canConnectSelectedConfiguration(target, generation: generation),
    );
    if (!ok && !_disposed && !_exitRequested && _notice == null) {
      _notice = '无法使用所选配置连接，请检查连接状态后重新选择。';
      _notify();
    }
    return ok;
  }

  Future<bool> connectSavedConfiguration(
    ConfigurationSummary saved, {
    required int generation,
  }) async {
    final ok = await connectSelectedConfiguration(
      saved,
      generation: generation,
    );
    if (!ok && !_disposed && !_exitRequested) {
      _notice = '配置已保存。 ${_notice ?? '请查看当前连接状态后手动连接。'}';
      _notify();
    }
    return ok;
  }

  Future<bool> createConfiguration({
    required String institutionProfileId,
    required String username,
    required String password,
    NetworkBindingPolicy networkBindingPolicy =
        const NetworkBindingPolicy.automatic(),
    InsecureStorageConfirmation? onInsecureStorageConfirmation,
    void Function(GuiMutationResult)? onResult,
  }) => _mutate(
    (client, allow) => client.configurationCreate(
      networkBindingPolicy: networkBindingPolicy,
      institutionProfileId: institutionProfileId,
      username: username,
      password: password,

      autoLogin: false,
      autoReconnect: true,
      allowInsecureStorage: allow,
    ),
    onResult: onResult,
    operation: GuiOperation.createConfiguration,
    onInsecureStorageConfirmation: onInsecureStorageConfirmation,
    allowed: (caps) => caps.canCreate,
  );

  Future<bool> updateConfiguration({
    required String configurationId,
    required String institutionProfileId,
    required String username,
    String? password,
    NetworkBindingPolicy? networkBindingPolicy,
    InsecureStorageConfirmation? onInsecureStorageConfirmation,
    void Function(GuiMutationResult)? onResult,
  }) => _mutate(
    (client, allow) => client.configurationUpdate(
      configurationId: configurationId,
      institutionProfileId: institutionProfileId,
      username: username,
      password: password,
      networkBindingPolicy: networkBindingPolicy,
      allowInsecureStorage: allow,
    ),
    onResult: onResult,
    changedConfigurationId: configurationId,
    operation: password == null
        ? GuiOperation.updateConfiguration
        : GuiOperation.updatePassword,
    onInsecureStorageConfirmation: onInsecureStorageConfirmation,
    allowed: (caps) => caps.matchesConfiguration(configurationId),
  );

  Future<bool> setPassword({
    required String configurationId,
    required String password,
    InsecureStorageConfirmation? onInsecureStorageConfirmation,
  }) => _mutate(
    (client, allow) => client.configurationSetPassword(
      configurationId: configurationId,
      password: password,
      allowInsecureStorage: allow,
    ),
    changedConfigurationId: configurationId,
    operation: GuiOperation.updatePassword,
    onInsecureStorageConfirmation: onInsecureStorageConfirmation,
    allowed: (caps) => caps.matchesConfiguration(configurationId),
  );

  Future<bool> startConfiguration(String configurationId) => _mutate(
    (client, allow) => client.sessionStartConfiguration(configurationId),
    connection: GuiConnectionActionKind.start,
    allowed: (caps) =>
        caps.canConnect &&
        caps.matchesConfiguration(configurationId) &&
        !sessionNeedsReset,
  );
  Future<bool> stopSession(String sessionId) => _mutate(
    (client, allow) => client.sessionStop(sessionId),
    connection: GuiConnectionActionKind.stop,
    allowed: (caps) => caps.canStop && caps.matchesSession(sessionId),
  );
  Future<bool> ensureSessionRunning(String sessionId) => _mutate(
    (client, allow) => client.sessionEnsureRunning(sessionId),
    connection: GuiConnectionActionKind.reconnect,
    allowed: (caps) =>
        caps.canConnect && caps.matchesSession(sessionId) && !sessionNeedsReset,
  );
  Future<bool> restartSession(String sessionId) => _mutate(
    (client, allow) => client.sessionRestart(sessionId),
    connection: GuiConnectionActionKind.reconnect,
    allowed: (caps) =>
        caps.canConnect && caps.matchesSession(sessionId) && !sessionNeedsReset,
  );

  Future<bool> resetSession(String sessionId, {required int generation}) =>
      _mutate(
        (client, allow) async {
          final result = await client.sessionRemove(sessionId);
          if (sessionId == _outdatedSessionId) _outdatedSessionId = null;
          return result;
        },
        fallback: '重置会话失败，请重试。',
        allowed: (capabilities) =>
            generation == _generation &&
            capabilities.resettableSession?.id == sessionId,
      );

  Future<bool> deleteConfiguration(
    String configurationId, {
    required String expectedVersion,
    InsecureStorageConfirmation? onInsecureStorageConfirmation,
  }) => _mutate(
    (client, allow) => client.configurationRemove(
      configurationId,
      expectedVersion: expectedVersion,
      allowInsecureStorage: allow,
    ),
    changedConfigurationId: configurationId,
    operation: GuiOperation.deleteConfiguration,
    onInsecureStorageConfirmation: onInsecureStorageConfirmation,
    fallback: '删除配置失败，请重试。',
    allowed: (capabilities) =>
        !capabilities.busy &&
        capabilities.editableTarget(configurationId)?.version ==
            expectedVersion,
  );

  String? _networkBindingErrorCode;
  String? get networkBindingErrorCode => _networkBindingErrorCode;

  String? get networkBindingUnavailable {
    if (state != GuiConnectionState.ready) return '通信尚未就绪，网络绑定暂不可编辑。';
    if (_client is! SidraviaNetworkClient) return '当前客户端不提供网络绑定；离线预览暂不可用。';
    if (snapshot?.network?.available != true) return '暂未获取网络信息，无法修改网卡设置。';
    return null;
  }

  bool canSaveNetworkBinding(
    String configurationId,
    NetworkBindingPolicy policy,
  ) =>
      networkBindingUnavailable == null &&
      capabilities.matchesConfiguration(configurationId) &&
      networkBindingEligible(snapshot?.network, policy);

  Future<bool> setNetworkBinding({
    required String configurationId,
    required NetworkBindingPolicy policy,
    InsecureStorageConfirmation? onInsecureStorageConfirmation,
  }) {
    if (!canSaveNetworkBinding(configurationId, policy)) {
      return Future.value(false);
    }
    _networkBindingErrorCode = null;
    if (capabilities.configuration!.networkBindingPolicy == policy) {
      return Future.value(true);
    }
    return _mutate(
      (client, allow) async {
        // Recheck no-op at dispatch, including after storage confirmation.
        if (capabilities.configuration?.networkBindingPolicy == policy) {
          return null;
        }
        try {
          _networkBindingErrorCode = null;
          return await (client as SidraviaNetworkClient)
              .configurationSetNetworkBindingPolicy(
                configurationId: configurationId,
                policy: policy,
                allowInsecureStorage: allow,
              );
        } on IpcRequestFailure catch (error) {
          _networkBindingErrorCode = error.code;
          rethrow;
        }
      },
      changedConfigurationId: configurationId,
      operation: GuiOperation.updateConfiguration,
      fallback: '无法保存网卡设置，请检查网卡和 IPv4 地址后重试。',
      onInsecureStorageConfirmation: onInsecureStorageConfirmation,
      allowed: (_) => canSaveNetworkBinding(configurationId, policy),
    );
  }

  Future<bool> setAutoLogin({
    required String configurationId,
    required bool autoLogin,
    String? expectedVersion,
    int? generation,
    InsecureStorageConfirmation? onInsecureStorageConfirmation,
  }) => _mutate(
    (client, allow) =>
        expectedVersion != null && client is SidraviaOverrideClient
        ? (client as SidraviaOverrideClient).saveConfigurationEdit(
            {
              'configurationId': configurationId,
              'expectedVersion': expectedVersion,
              'autoLogin': autoLogin,
            },
            creating: false,
            allowInsecureStorage: allow,
          )
        : client.configurationSetAutoLogin(
            configurationId: configurationId,
            autoLogin: autoLogin,
            allowInsecureStorage: allow,
          ),
    fallback: '自动登录设置失败，请重试。',
    operation: GuiOperation.autoLogin,
    onInsecureStorageConfirmation: onInsecureStorageConfirmation,
    allowed: (caps) => expectedVersion != null
        ? generation == _generation &&
              !caps.busy &&
              supportsOverrideEditing &&
              caps.editableTarget(configurationId)?.version == expectedVersion
        : caps.canEditAutoLogin && caps.configuration?.id == configurationId,
  );

  Future<bool> setOrdinaryAutomation({
    ConfigurationSummary? target,
    bool? autoLogin,
    bool? autoReconnect,
    InsecureStorageConfirmation? onInsecureStorageConfirmation,
  }) {
    final generation = _generation;
    return _mutate(
      (client, allow) =>
          (client as SidraviaOrdinaryAutomationClient).updateOrdinaryAutomation(
            target: target,
            autoLogin: autoLogin,
            autoReconnect: autoReconnect,
            allowInsecureStorage: allow,
          ),
      operation: target != null
          ? GuiOperation.selectConfiguration
          : autoLogin != null
          ? GuiOperation.autoLogin
          : GuiOperation.autoReconnect,
      onInsecureStorageConfirmation: onInsecureStorageConfirmation,
      fallback: '连接设置保存失败，请重试。',
      allowed: (caps) =>
          generation == _generation &&
          caps.canSetOrdinaryAutomation &&
          (target == null ||
              target.version?.isNotEmpty == true &&
                  caps.editableTarget(target.id)?.version == target.version),
    );
  }

  Future<bool> setAutoReconnect({
    required String configurationId,
    required bool autoReconnect,
    String? expectedVersion,
    int? generation,
    InsecureStorageConfirmation? onInsecureStorageConfirmation,
  }) => _mutate(
    (client, allow) =>
        expectedVersion != null && client is SidraviaOverrideClient
        ? (client as SidraviaOverrideClient).saveConfigurationEdit(
            {
              'configurationId': configurationId,
              'expectedVersion': expectedVersion,
              'autoReconnect': autoReconnect,
            },
            creating: false,
            allowInsecureStorage: allow,
          )
        : client.configurationSetAutoReconnect(
            configurationId: configurationId,
            autoReconnect: autoReconnect,
            allowInsecureStorage: allow,
          ),
    fallback: '自动重连设置失败，请重试。',
    operation: GuiOperation.autoReconnect,
    onInsecureStorageConfirmation: onInsecureStorageConfirmation,
    allowed: (caps) => expectedVersion != null
        ? generation == _generation &&
              !caps.busy &&
              supportsOverrideEditing &&
              caps.editableTarget(configurationId)?.version == expectedVersion
        : caps.canEditAutoReconnect &&
              caps.configuration?.id == configurationId,
  );

  /// Graceful exit requested by the tray or an explicit system maintenance intent.
  ///
  /// Serializes with an in-flight poll/mutation, cancels future polling and
  /// submits the existing typed `daemon.stop` at most once within a bounded
  /// wait. Business, transport, protocol and timeout failures never prevent
  /// final native destruction; this future always completes.
  Future<bool> exitAndDisconnect() async {
    if (_exitRequested) return false;
    _exitRequested = true;
    _timer?.cancel();
    _timer = null;
    final deadline = DateTime.now().add(stopTimeout);
    try {
      final current = _transition;
      if (current != null) {
        try {
          final remaining = deadline.difference(DateTime.now());
          if (remaining <= Duration.zero) return false;
          await current.timeout(remaining);
        } on Object {
          return false;
        }
      }
      _timer?.cancel();
      _timer = null;
      if (_disposed) return false;
      if (!ownsDesktopBackend) return true;
      final generation = _generation;
      final client = _client;
      if (client is! SidraviaDesktopClient) return false;
      try {
        final remaining = deadline.difference(DateTime.now());
        if (remaining <= Duration.zero) return false;
        await client.daemonStop().timeout(remaining);
        return !_disposed && generation == _generation;
      } on Object {
        return false;
      }
    } finally {
      final releasing = _releaseResources();
      final remaining = deadline.difference(DateTime.now());
      if (remaining > Duration.zero) {
        try {
          await releasing.timeout(remaining);
        } on Object {
          /* Owned by close(). */
        }
      }
    }
  }

  void _attach(SidraviaIpcClient client, GuiBootstrap bootstrap) {
    _serviceIdentity = bootstrap is WindowsServiceBootstrap ? bootstrap : null;
    final identity = switch (bootstrap) {
      WindowsServiceBootstrap() => bootstrap.serviceGeneration,
      ApplicationBootstrap() => bootstrap.token,
    };
    if (_daemonIdentity != identity) {
      _dismissedIssueRevision = null;
      _daemonIdentity = identity;
    }
    _client = client;
  }

  Future<void> _start() async {
    final firstOpen = _firstOpen;
    _firstOpen = false;
    final generation = ++_generation;
    try {
      _timer?.cancel();
      _timer = null;
      await _releaseResources();
      if (!_canContinue(generation)) return;
      _state = _snapshot == null
          ? GuiConnectionState.bootstrapping
          : GuiConnectionState.stale;
      _failure = null;
      _notice = null;
      _notify();
      final source = bootstrapper;
      final explicitStart = _explicitStart;
      _explicitStart = false;
      final boot = firstOpen && source is GuiExplicitStarter
          ? await source.bootstrap()
          : explicitStart && source is GuiExplicitStarter
          ? await (source as GuiExplicitStarter).startExplicitly()
          : _managedReconnect
          ? (source is GuiManagedBootstrapper
                ? await (source as GuiManagedBootstrapper)
                      .connectManagedBackend()
                : const GuiBootstrapResult.failure(GuiBootstrapFailure.failed))
          : attachedToHeadless
          ? (source is GuiHeadlessBootstrapper
                ? await (source as GuiHeadlessBootstrapper)
                      .connectHeadlessBackend()
                : const GuiBootstrapResult.failure(GuiBootstrapFailure.failed))
          : await source.bootstrap();
      if (!_canContinue(generation)) return;
      if (!boot.isSuccess) {
        _setFailure(boot.failure!);
        return;
      }
      final bootstrap = boot.value!;
      _backendMode = bootstrap.mode;
      if (bootstrap is WindowsServiceBootstrap) _machineService = true;
      if (_serviceManaged || _machineService) _managedReconnect = true;
      if (_machineService && bootstrap is! WindowsServiceBootstrap) {
        _setFailure(GuiBootstrapFailure.failed);
        return;
      }
      final client = await connector(bootstrap);
      if (!_canContinue(generation)) {
        await _closeQuietly(client);
        return;
      }
      _attach(client, bootstrap);
      await _refresh(generation, client);
    } on Object catch (error) {
      if (_current(generation)) _setFailure(_ipcFailure(error));
    } finally {
      if (_generation == generation) {
        _transition = null;
        _userBusy = false;
        _scheduleReconnect();
      }
      _notify();
    }
  }

  Future<bool> _mutate(
    Future<Object?> Function(SidraviaIpcClient, bool) action, {
    GuiConnectionActionKind? connection,
    void Function(GuiMutationResult)? onResult,
    String fallback = '操作失败，请刷新后重试。',
    GuiOperation operation = GuiOperation.connection,
    InsecureStorageConfirmation? onInsecureStorageConfirmation,
    bool allowInsecureStorage = false,
    String? changedConfigurationId,
    bool Function(GuiCapabilities capabilities)? allowed,
  }) async {
    if (_exitRequested || _disposed || _maintenanceFrozen) return false;
    final current = _transition;
    if (current != null) {
      if (_userBusy) return false;
      await current;
    }
    if (_transition != null ||
        _exitRequested ||
        _maintenanceFrozen ||
        _state != GuiConnectionState.ready ||
        _client == null) {
      return false;
    }
    if (allowed != null && !allowed(capabilities)) return false;
    _userBusy = true;
    _pendingConnection = connection;
    final generation = _generation;
    final completer = Completer<GuiMutationResult>();
    _transition = _runMutation(
      action,
      completer,
      fallback,
      operation,
      allowInsecureStorage,
      changedConfigurationId,
    );
    _notify();
    final result = await completer.future;
    if (result.errorCode != 'insecure_storage_confirmation_required' ||
        allowInsecureStorage ||
        onInsecureStorageConfirmation == null) {
      onResult?.call(result);
      return result.succeeded;
    }
    final confirmed = await onInsecureStorageConfirmation(operation);
    if (!confirmed || !_canContinue(generation)) return false;
    return _mutate(
      action,
      onResult: onResult,
      fallback: fallback,
      operation: operation,
      allowed: allowed,
      changedConfigurationId: changedConfigurationId,
      allowInsecureStorage: true,
    );
  }

  Future<void> _runMutation(
    Future<Object?> Function(SidraviaIpcClient, bool) action,
    Completer<GuiMutationResult> completer,
    String fallback,
    GuiOperation operation,
    bool allowInsecureStorage,
    String? changedConfigurationId,
  ) async {
    final generation = _generation;
    final client = _client!;
    _timer?.cancel();
    _timer = null;
    _notice = null;
    try {
      await action(client, allowInsecureStorage);
      if (!_canUseClient(generation, client)) {
        completer.complete(const GuiMutationResult(false, null, true));
        return;
      }
      await _refresh(generation, client);
      completer.complete(
        GuiMutationResult(_state == GuiConnectionState.ready, null, true),
      );
    } on IpcRequestFailure catch (error) {
      if (_ownsClient(generation, client)) {
        if (error.code == 'configuration_session_invalidation_failed') {
          if (changedConfigurationId != null) {
            final affected = _snapshot?.sessions
                .where((s) => s.configurationId == changedConfigurationId)
                .singleOrNull;
            if (affected != null) _outdatedSessionId = affected.id;
          }
          await _refresh(generation, client);
        }
        _notice = _guidance(operation, error.code, fallback);
        _scheduleRefresh(generation, client);
        _notify();
      }
      completer.complete(
        GuiMutationResult(
          false,
          error.code,
          error.code == 'configuration_session_invalidation_failed',
        ),
      );
    } on Object catch (error) {
      if (_ownsClient(generation, client)) {
        await _invalidate(generation, client, error);
        if (_current(generation)) {
          _notice = '尚未确认操作结果，请在通信恢复后查看状态。';
          _notify();
        }
      }
      completer.complete(const GuiMutationResult(false, null, false, true));
    } finally {
      _pendingConnection = null;
      if (_generation == generation) {
        _transition = null;
        _userBusy = false;
      }
      _notify();
    }
  }

  Future<void> _invalidate(
    int generation,
    SidraviaIpcClient client,
    Object error,
  ) async {
    if (!_ownsClient(generation, client)) return;
    _timer?.cancel();
    _timer = null;
    _state = _snapshot == null
        ? GuiConnectionState.failed
        : GuiConnectionState.stale;
    _failure = error is GuiBootstrapFailure ? error : _ipcFailure(error);
    _notice = null;
    // Detach synchronously before awaiting cancellation: duplicate terminal
    // callbacks and any completion of an old RPC are now inert.
    final releasing = _releaseResources();
    _notify();
    unawaited(refreshUserService());
    await releasing;
    if (_canContinue(generation)) _scheduleReconnect();
  }

  void _scheduleReconnect() {
    if (_disposed ||
        _exitRequested ||
        _client != null ||
        _failure?.code == 'unsupported_platform' ||
        _pauseServiceReconnect ||
        _coreRestartFailed ||
        _timer != null) {
      return;
    }
    final delay = Duration(
      microseconds:
          (reconnectDelay.inMicroseconds * (1 << _retryAttempt.clamp(0, 5)))
              .clamp(1000, 30000000),
    );
    _timer = Timer(delay, () {
      _timer = null;
      if (_disposed || _exitRequested) return;
      if (_transition != null || _userServiceAction != null) {
        _scheduleReconnect();
        return;
      }
      _retryAttempt = (_retryAttempt + 1).clamp(0, 5);
      unawaited(start());
    });
  }

  Future<void> _releaseResources() {
    _maintenanceTimer?.cancel();
    _maintenanceTimer = null;
    if (attachedToHeadless) {
      // This client observes maintenance without participating in the handoff.
      _maintenanceFrozen = false;
    }
    final client = _client;
    final events = _events;
    final subscription = _subscription;
    _client = null;
    _serviceIdentity = null;
    _events = null;
    _subscription = null;
    final previous = _releasing;
    return _releasing = () async {
      await previous;
      // Close the transport first, aborting any pending RPC. Cancellation
      // cannot then compete with that RPC for the sole request slot.
      await _closeQuietly(client);
      try {
        await events?.cancel();
      } on Object {
        /* Closure is final. */
      }
      try {
        await subscription?.close();
      } on Object {
        /* Closure is final. */
      }
    }();
  }

  GuiBootstrapFailure _ipcFailure(Object error) => guiIpcFailure(
    error is IpcTransportException
        ? error.code
        : error is IpcRequestFailure
        ? 'ipc_business_rejected'
        : 'ipc_protocol_error',
  );

  String _guidance(GuiOperation operation, String code, String fallback) =>
      switch (code) {
        'configuration_session_invalidation_failed' =>
          '配置已提交，旧会话清理未完成。请在“连接与诊断”中移除当前会话。',
        'profile_not_found' => '找不到该机构的配置，请刷新。',
        'configuration_version_conflict' => '配置已更改，请重新读取后再继续。',
        'configuration_conflict' => '连接配置已存在，请刷新。',
        'credential_missing' => '找不到此配置的已保存密码，请编辑配置并重新输入密码',
        'credential_locked' => '系统密钥环已锁定，请解锁后重试',
        'credential_store_unavailable' => '系统密钥环暂不可用，请检查密码存储服务后重试',
        'credential_store_no_provider' ||
        'credential_store_unsupported' => '当前环境没有可用的系统密钥环。',
        'credential_store_timeout' => '访问密码存储超时，请重试。',
        'credential_operation_canceled' => '已取消密码存储操作。',
        'credential_helper_failure' => '密码存储组件缺失或运行异常，请检查安装是否完整。',
        'credential_insecure_transport' => '无法与系统密钥环建立加密会话。',
        'credential_store_failure' => '无法访问密码存储，请查看诊断后重试。',
        'insecure_storage_confirmation_required' =>
          operation.insecureStorageGuidance,
        'maintenance_active' => '后台正在维护，请稍后重试。',
        'session_state_conflict' => '当前状态无法执行此操作。',
        'session_active_conflict' => '已有认证会话，请刷新。',
        'session_not_found' => '找不到该会话，请刷新。',
        'configuration_not_found' => '找不到该连接配置，请刷新。',
        'configuration_auto_login_conflict' => '其他配置已开启自动登录，请先检查自动登录设置。',
        _ => fallback,
      };

  bool _current(int generation) => !_disposed && generation == _generation;

  bool _canContinue(int generation) => !_exitRequested && _current(generation);

  bool _ownsClient(int generation, SidraviaIpcClient client) =>
      _current(generation) && identical(_client, client);

  bool _canUseClient(int generation, SidraviaIpcClient client) =>
      !_exitRequested && _ownsClient(generation, client);

  Future<void> _closeQuietly(SidraviaIpcClient? client) async {
    if (client == null) return;
    try {
      await client.close();
    } on Object {
      // A close failure must not escape the controller lifecycle boundary.
    }
  }

  void _setFailure(GuiBootstrapFailure failure) {
    if (failure.code == 'daemon_stopped') _multiNoticeDismissed = false;
    _failure = failure;
    if (failure.code == 'installation_mismatch') _notice = failure.message;
    _state = _snapshot != null
        ? GuiConnectionState.stale
        : failure.code == 'unsupported_platform'
        ? GuiConnectionState.unsupported
        : GuiConnectionState.failed;
    _notify();
    unawaited(refreshUserService());
  }

  void _notify() {
    if (!_disposed) {
      presentationClock.update(connectionPresentation.establishedAt);
      _updateBusiness();
      notifyListeners();
    }
  }

  /// Await owned IPC resources and any late bootstrap/connector completion.
  Future<void> close() {
    if (_closed != null) return _closed!;
    _exitRequested = true;
    presentationClock.update(null, active: false);
    ++_generation;
    _timer?.cancel();
    _timer = null;
    final transition = _transition;
    final serviceAction = _userServiceAction;
    final businessClosing = business.close();
    final releasing = _releaseResources();
    return _closed = () async {
      await releasing;
      await transition;
      await serviceAction;
      await businessClosing;
      await _releaseResources();
    }();
  }

  @override
  void dispose() {
    if (_disposed) return;
    _disposed = true;
    unawaited(close());
    business.dispose();
    presentationClock.dispose();
    super.dispose();
  }
}
