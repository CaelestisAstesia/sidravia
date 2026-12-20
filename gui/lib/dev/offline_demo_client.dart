import 'package:flutter/foundation.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';

/// Memory-only replacement at the existing typed client boundary.
/// No process, filesystem, socket, HTTP client or credential store is used.
class OfflineDemoClient extends ChangeNotifier
    implements
        SidraviaIpcClient,
        SidraviaNetworkClient,
        SidraviaBusinessClient,
        SidraviaIssuesClient,
        SidraviaOrdinaryAutomationClient {
  OfflineDemoClient({DateTime? now}) : _fixedNow = now {
    _sessionAutoReconnect =
        _configurations[_demoConfiguration.id]!.autoReconnect;
    _session = _newSession(
      _demoConfiguration,
      'authenticated',
      establishedAt: _now.subtract(const Duration(hours: 2, minutes: 18)),
    );
  }

  final DateTime? _fixedNow;
  DateTime get _now => _fixedNow ?? DateTime.now();

  @override
  Future<NetworkInterfacesSnapshot> networkInterfaces() async =>
      NetworkInterfacesSnapshot(
        available: true,
        revision: BigInt.one,
        interfaces: [
          NetworkInterfaceRow(
            interfaceId: 'demo-iface',
            displayName: '模拟以太网',
            operationalState: 'up',
            physicalMedium: 'wired',
            hardwareBacked: true,
            physicalConnectorPresent: true,
            filterInterface: false,
            endpointInterface: false,
            addressAssignmentMethod: 'dhcp',
            ipv4Assignments: [
              NetworkIPv4Assignment(
                address: '192.0.2.4',
                prefixLength: 24,
                automaticCandidate: true,
                explicitBindable: true,
              ),
            ],
          ),
        ],
      );
  @override
  Future<ConfigurationSummary> configurationSetNetworkBindingPolicy({
    required String configurationId,
    required NetworkBindingPolicy policy,
    bool allowInsecureStorage = false,
  }) => configurationUpdate(
    configurationId: configurationId,
    institutionProfileId: _requireConfiguration(configurationId)
        .institutionProfileId,
    username: _requireConfiguration(configurationId).username,
    networkBindingPolicy: policy,
    allowInsecureStorage: allowInsecureStorage,
  );

  static const profile = InstitutionProfile(
    id: 'jlu-521d',
    displayName: '吉林大学',
    protocolId: 'drcom521d',
    announcement: AnnouncementMetadata(
      url: 'http://login.jlu.edu.cn/notice.php?id=',
      clientWidth: 600,
      clientHeight: 460,
    ),
  );
  int _configurationRevision = 0;
  static const _demoConfiguration = ConfigurationSummary(
    id: 'demo-config',
    version: '0',
    displayName: '吉林大学',
    institutionProfileId: 'jlu-521d',
    institutionDisplayName: '吉林大学',
    authenticationProtocolId: 'drcom521d',
    username: 'student01',
    credentialStored: true,
    storageProtection: 'protected',
  );
  static const _secondConfiguration = ConfigurationSummary(
    id: 'demo-lab',
    version: '0',
    displayName: '实验室有线',
    institutionProfileId: 'jlu-521d',
    institutionDisplayName: '吉林大学',
    authenticationProtocolId: 'drcom521d',
    username: 'student02',
    credentialStored: true,
    storageProtection: 'protected',
  );
  final _configurations = {_demoConfiguration.id: _demoConfiguration};
  String? _selectedConfigurationId = _demoConfiguration.id;
  bool _autoLogin = false;
  bool _autoReconnect = true;
  bool _multiSession = false;
  bool _legacyAutoLoginConflict = false;
  String? _startupCredentialCode;
  String? _demoCredentialFailure;
  BigInt _issuesRevision = BigInt.zero;

  void _setLegacyLoginConflict(bool visible) {
    if (_legacyAutoLoginConflict == visible) return;
    _legacyAutoLoginConflict = visible;
    _issuesRevision += BigInt.one;
  }

  void _setStartupCredentialCode(String? code) {
    if (_startupCredentialCode == code) return;
    _startupCredentialCode = code;
    _issuesRevision += BigInt.one;
  }

  @override
  Future<DaemonIssues> daemonIssues() async => DaemonIssues(
    _issuesRevision,
    _legacyAutoLoginConflict ? _orderedConfigurationIds : const [],
    startupCredentialCode: _startupCredentialCode,
  );

  @override
  Future<OrdinaryAutomation> ordinaryAutomation() async => OrdinaryAutomation(
    selectedConfigurationId: _selectedConfigurationId,
    autoLogin: _autoLogin,
    autoReconnect: _autoReconnect,
  );

  @override
  Future<OrdinaryAutomation> updateOrdinaryAutomation({
    ConfigurationSummary? target,
    bool? autoLogin,
    bool? autoReconnect,
    bool allowInsecureStorage = false,
  }) async {
    if (target != null) {
      if (_requireConfiguration(target.id).version != target.version) {
        throw const IpcRequestFailure('configuration_version_conflict');
      }
      _selectedConfigurationId = target.id;
    }
    _autoLogin = autoLogin ?? _autoLogin;
    _autoReconnect = autoReconnect ?? _autoReconnect;
    if (!_autoLogin || _selectedConfigurationId != _demoConfiguration.id) {
      _setStartupCredentialCode(null);
    }
    _setLegacyLoginConflict(false);
    _record('configuration.set_ordinary_automation', '已保存模拟连接设置；仅保留在本次演示内存中');
    return ordinaryAutomation();
  }

  SessionSummary? _session;
  bool? _sessionAutoReconnect;
  BigInt _revision = BigInt.zero;
  int _sessionSerial = 0;
  String _feedback = '模拟已连接；没有连接真实校园网';
  final List<String> _operations = [];
  bool _closed = false;
  int? _businessMessageCount;

  String get feedback => _feedback;
  List<String> get operations => List.unmodifiable(_operations);
  bool get closed => _closed;

  void selectScenario(String scenario) {
    _businessMessageCount = switch (scenario) {
      'authenticated_business' => 2,
      'authenticated_business_one' => 1,
      'authenticated_business_empty' => 0,
      _ => null,
    };
    final credentialCode = switch (scenario) {
      'missing_password' => 'credential_missing',
      'locked_keyring' => 'credential_locked',
      _ => null,
    };
    _demoCredentialFailure = credentialCode;
    _setStartupCredentialCode(credentialCode);
    final state = _businessMessageCount != null
        ? 'authenticated'
        : credentialCode != null
        ? 'suspended'
        : scenario;
    _multiSession = scenario == 'multi_session';
    final legacyConflict = scenario == 'legacy_auto_login_conflict';
    _setLegacyLoginConflict(legacyConflict);
    if (legacyConflict || credentialCode != null) {
      _autoLogin = credentialCode != null;
      _selectedConfigurationId = _demoConfiguration.id;
    }
    _configurations.remove(_secondConfiguration.id);
    if (scenario == 'empty') {
      _configurations.clear();
      _session = null;
    } else {
      final configuration = _configurations.putIfAbsent(
        _demoConfiguration.id,
        () => _demoConfiguration,
      );
      if (scenario == 'multiple_configurations' || legacyConflict) {
        _configurations[_secondConfiguration.id] = _secondConfiguration;
        _session = null;
      } else if (_multiSession || credentialCode != null) {
        _session = null;
      } else {
        _session = _newSession(
          configuration,
          state,
          establishedAt: state == 'authenticated'
              ? _now.subtract(const Duration(hours: 2, minutes: 18))
              : null,
        );
        _sessionAutoReconnect = configuration.autoReconnect;
      }
    }
    if (!_configurations.containsKey(_selectedConfigurationId)) {
      _selectedConfigurationId = _configurations.keys.firstOrNull;
    }
    _record('demo.scenario', '已切换模拟场景：$scenario；无真实网络操作');
  }

  @override
  BusinessQuery queryBusiness(String sessionId) {
    final session = _requireSession(sessionId);
    final receivedAt = session.authenticationEstablishedAt ?? _now;
    final count = _businessMessageCount;
    return _OfflineBusinessQuery(
      BusinessSnapshot(
        sessionId: session.id,
        runGeneration: session.protocolSocket.runGeneration,
        revision: session.revision,
        current: session.state == SessionState.authenticated,
        statisticsSupported: count != null,
        textSupported: count != null,
        statistics: count != null
            ? AccountStatistics(receivedAt, 126418944, 12345)
            : null,
        messages: [
          if (count != null && count > 1)
            ServerTextMessage(
              '1',
              receivedAt,
              'Offline demo: campus maintenance at 22:00.',
            ),
          if (count != null && count > 0)
            ServerTextMessage(
              '2',
              receivedAt,
              'Offline demo: campus network service is operating normally.',
            ),
        ],
        updatedAt: receivedAt,
      ),
    );
  }

  void _record(String operation, String feedback) {
    _operations.add(operation);
    _feedback = feedback;
    notifyListeners();
  }

  ConfigurationSummary _requireConfiguration(String? id) {
    final c = _configurations[id];
    if (c == null) {
      throw const IpcRequestFailure('configuration_not_found');
    }
    return c;
  }

  SessionSummary _requireSession(String id) {
    final s = _session;
    if (s == null || s.id != id) {
      throw const IpcRequestFailure('session_not_found');
    }
    return s;
  }

  SessionSummary _newSession(
    ConfigurationSummary c,
    String state, {
    DateTime? establishedAt,
  }) {
    return SessionSummary(
      id: _sessionSerial == 0 ? 'demo-session' : 'demo-session-$_sessionSerial',
      configurationId: c.id,
      displayName: c.displayName,
      accountName: c.username,
      state: SessionState.decode(state),
      intent: state == 'suspended'
          ? SessionIntent.suspendAuthentication
          : SessionIntent.maintainAuthentication,
      selectedNetworkBinding: const SessionNetworkBinding(
        interfaceId: 'demo-ethernet',
        displayName: '以太网',
        localIpv4Address: '192.168.1.20',
      ),
      authenticationEstablishedAt: establishedAt,
      lastAuthenticationFailure: state == 'blocked_by_error'
          ? const SessionAuthenticationFailure(
              code: 'credential_invalid',
              description: '服务器拒绝了本次认证',
              handlingRecommendation: '请先核对账号或密码，再重新尝试连接。',
            )
          : null,
      revision: _revision += BigInt.one,
    );
  }

  ConfigurationSummary _replaceConfiguration(
    ConfigurationSummary c, {
    String? username,
    String? displayName,
    String? institutionProfileId,
    bool? credentialStored,
    ConfigurationPasswordStorage? passwordStorage,
    bool? autoLogin,
    bool? autoReconnect,
    NetworkBindingPolicy? networkBindingPolicy,
  }) {
    return _configurations[c.id] = ConfigurationSummary(
      id: c.id,
      version: '${++_configurationRevision}',
      displayName: displayName ?? c.displayName,
      institutionProfileId: institutionProfileId ?? c.institutionProfileId,
      institutionDisplayName: c.institutionDisplayName,
      authenticationProtocolId: c.authenticationProtocolId,
      username: username ?? c.username,
      credentialStored: credentialStored ?? c.credentialStored,
      storageProtection: c.storageProtection,
      passwordStorage: passwordStorage ?? c.passwordStorage,
      networkBindingPolicy: networkBindingPolicy ?? c.networkBindingPolicy,
      autoLogin: autoLogin ?? c.autoLogin,
      autoReconnect: autoReconnect ?? c.autoReconnect,
    );
  }

  @override
  Future<DaemonStatus> daemonStatus() async => DaemonStatus(
    productVersion: 'offline-demo',
    buildId: 'offline-demo',
    pid: 1,
    status: 'running',
    mode: 'desktop',
    logLevel: 'info', // Mocked offline status; no real core is running.
    sessionMode: _multiSession
        ? DaemonSessionMode.multi
        : DaemonSessionMode.single,
    desktopOwnerPid: 1,
  );
  @override
  Future<List<InstitutionProfile>> profileList() async => const [profile];
  List<String> get _orderedConfigurationIds =>
      _configurations.keys.toList()..sort();

  @override
  Future<List<ConfigurationSummary>> configurationList() async => [
    for (final id in _orderedConfigurationIds) _configurations[id]!,
  ];
  @override
  Future<List<SessionSummary>> sessionList() async => [?_session];

  @override
  Future<ConfigurationSummary> configurationCreate({
    required NetworkBindingPolicy networkBindingPolicy,
    required String institutionProfileId,
    required String username,
    required String password,
    required bool autoLogin,
    required bool autoReconnect,
    required bool allowInsecureStorage,
  }) async {
    if (institutionProfileId != profile.id) {
      throw const IpcRequestFailure('profile_not_found');
    }
    final configuration = ConfigurationSummary(
      id: _configurations.containsKey(_demoConfiguration.id)
          ? 'demo-config-${_configurationRevision + 1}'
          : _demoConfiguration.id,
      version: '${++_configurationRevision}',
      displayName: profile.displayName,
      institutionProfileId: profile.id,
      institutionDisplayName: profile.displayName,
      authenticationProtocolId: profile.protocolId,
      username: username,
      credentialStored: password.isNotEmpty,
      storageProtection: 'protected',
      networkBindingPolicy: networkBindingPolicy,
      autoLogin: autoLogin,
      autoReconnect: autoReconnect,
    );
    _configurations[configuration.id] = configuration;
    _selectedConfigurationId ??= configuration.id;
    _record('configuration.create', '已模拟创建配置；密码内容未保存');
    return configuration;
  }

  @override
  Future<ConfigurationSummary> configurationUpdate({
    required String configurationId,
    required String institutionProfileId,
    required String username,
    String? password,
    NetworkBindingPolicy? networkBindingPolicy,
    bool allowInsecureStorage = false,
  }) async {
    final previous = _requireConfiguration(configurationId);
    if (institutionProfileId != profile.id) {
      throw const IpcRequestFailure('profile_not_found');
    }
    final c = _replaceConfiguration(
      previous,
      username: username,
      institutionProfileId: institutionProfileId,
      networkBindingPolicy: networkBindingPolicy,
      credentialStored: password == null ? previous.credentialStored : true,
    );
    if (configurationId == _demoConfiguration.id) {
      _setStartupCredentialCode(null);
      if (password != null && _demoCredentialFailure == 'credential_missing') {
        _demoCredentialFailure = null;
      }
    }
    if (username != previous.username ||
        institutionProfileId != previous.institutionProfileId ||
        password != null ||
        (networkBindingPolicy != null &&
            networkBindingPolicy != previous.networkBindingPolicy)) {
      _clearSessionFor(configurationId);
    }
    _record('configuration.update', '已模拟保存配置；仅保留在本次演示内存中');
    return c;
  }

  @override
  Future<ConfigurationSummary> configurationSetPassword({
    required String configurationId,
    required String password,
    bool allowInsecureStorage = false,
  }) async {
    final c = _replaceConfiguration(
      _requireConfiguration(configurationId),
      credentialStored: password.isNotEmpty,
    );
    if (configurationId == _demoConfiguration.id) {
      _setStartupCredentialCode(null);
      if (password.isNotEmpty &&
          _demoCredentialFailure == 'credential_missing') {
        _demoCredentialFailure = null;
      }
    }
    _clearSessionFor(configurationId);
    _record('configuration.set_password', '已模拟设置密码；密码内容未保存');
    return c;
  }

  @override
  Future<ConfigurationSummary> configurationSetAutoLogin({
    required String configurationId,
    required bool autoLogin,
    bool allowInsecureStorage = false,
  }) async {
    final c = _replaceConfiguration(
      _requireConfiguration(configurationId),
      autoLogin: autoLogin,
    );
    _record(
      'configuration.set_auto_login',
      '已模拟${autoLogin ? '启用' : '关闭'}自动登录；不会执行真实认证',
    );
    return c;
  }

  @override
  Future<ConfigurationSummary> configurationSetAutoReconnect({
    required String configurationId,
    required bool autoReconnect,
    bool allowInsecureStorage = false,
  }) async {
    final c = _replaceConfiguration(
      _requireConfiguration(configurationId),
      autoReconnect: autoReconnect,
    );
    _record('configuration.set_auto_reconnect', '已模拟保存自动重连设置；当前模拟会话保持不变');
    return c;
  }

  @override
  Future<ConfigurationRemoveResult> configurationRemove(
    String configurationId, {
    required String expectedVersion,
    bool allowInsecureStorage = false,
  }) async {
    if (_requireConfiguration(configurationId).version != expectedVersion) {
      throw const IpcRequestFailure('configuration_version_conflict');
    }
    if (_selectedConfigurationId == configurationId) {
      final ids = _orderedConfigurationIds;
      final index = ids.indexOf(configurationId);
      _selectedConfigurationId = index + 1 < ids.length
          ? ids[index + 1]
          : index > 0
          ? ids[index - 1]
          : null;
    }
    _configurations.remove(configurationId);
    _setLegacyLoginConflict(false);
    if (configurationId == _demoConfiguration.id) {
      _demoCredentialFailure = null;
      _setStartupCredentialCode(null);
    }
    _clearSessionFor(configurationId);
    _record('configuration.remove', '已模拟删除配置');
    return ConfigurationRemoveResult(
      configurationId: configurationId,
      status: 'removed',
    );
  }

  Future<ConfigurationOverride> configurationOverride(
    String id, {
    String? expectedDocument,
  }) async => (
    configuration: _requireConfiguration(id),
    document: null,
    matchesDocument: expectedDocument == null ? null : false,
  );

  Future<OverrideValidation> validateOverride(
    String profile,
    String document,
  ) async => (valid: false, field: null);

  Future<ConfigurationSummary> saveConfigurationEdit(
    Map<String, Object?> fields, {
    required bool creating,
    required bool allowInsecureStorage,
  }) async {
    if (fields.containsKey('overrideDocument')) {
      throw const IpcRequestFailure('unsupported');
    }
    final policy = fields.containsKey('networkBindingPolicy')
        ? NetworkBindingPolicy.decode(fields['networkBindingPolicy'])
        : null;
    final name = fields['displayName'] as String?;
    final password = fields['password'] as String?;
    final storage = password == null
        ? null
        : ConfigurationPasswordStorage.decode(
            fields['passwordStorage'] ?? 'keyring',
          );
    if (creating) {
      final configuration = await configurationCreate(
        networkBindingPolicy: policy ?? const NetworkBindingPolicy.automatic(),
        institutionProfileId: fields['institutionProfileId'] as String,
        username: fields['username'] as String,
        password: password!,
        autoLogin: fields['autoLogin'] as bool,
        autoReconnect: fields['autoReconnect'] as bool,
        allowInsecureStorage: allowInsecureStorage,
      );
      return _replaceConfiguration(
        configuration,
        displayName: name,
        passwordStorage: storage,
      );
    }
    final configuration = _requireConfiguration(
      fields['configurationId'] as String,
    );
    if (configuration.version != fields['expectedVersion']) {
      throw const IpcRequestFailure('configuration_version_conflict');
    }
    final updated = await configurationUpdate(
      configurationId: configuration.id,
      institutionProfileId:
          fields['institutionProfileId'] as String? ??
          configuration.institutionProfileId,
      username: fields['username'] as String? ?? configuration.username,
      password: password,
      networkBindingPolicy: policy,
      allowInsecureStorage: allowInsecureStorage,
    );
    return name == null && storage == null
        ? updated
        : _replaceConfiguration(
            updated,
            displayName: name,
            passwordStorage: storage,
          );
  }

  Future<SessionSummary> startConfigurationVersion(
    String id,
    String version,
  ) async {
    if (_requireConfiguration(id).version != version) {
      throw const IpcRequestFailure('configuration_version_conflict');
    }
    return sessionStartConfiguration(id);
  }

  @override
  Future<SessionSummary> sessionStartConfiguration(
    String configurationId,
  ) async {
    final configuration = _requireConfiguration(configurationId);
    final credential = _demoCredentialFailure;
    if (credential != null && configurationId == _demoConfiguration.id) {
      throw IpcRequestFailure(credential);
    }
    if (_session == null ||
        (_session!.configurationId != configurationId &&
            _session!.state == SessionState.suspended)) {
      _sessionSerial++;
      _sessionAutoReconnect = configuration.autoReconnect;
    } else if (_session!.state == SessionState.suspended ||
        _session!.state == SessionState.stopping) {
      _applyPendingReconnectPolicy(configuration);
    } else {
      _record('session.start_configuration', '已保留当前模拟连接；没有进行真实认证');
      return _session!;
    }
    _session = _newSession(configuration, 'authenticated', establishedAt: _now);
    _record('session.start_configuration', '已模拟连接成功；没有进行真实认证');
    return _session!;
  }

  @override
  Future<SessionSummary> sessionStop(String sessionId) async {
    final configuration = _requireConfiguration(
      _requireSession(sessionId).configurationId,
    );
    _session = _newSession(configuration, 'suspended');
    _record('session.stop', '已模拟断开连接；没有影响真实网络');
    return _session!;
  }

  @override
  Future<SessionSummary> sessionEnsureRunning(String sessionId) async {
    final configuration = _requireConfiguration(
      _requireSession(sessionId).configurationId,
    );
    if (_session!.state != SessionState.suspended &&
        _session!.state != SessionState.stopping) {
      _record('session.ensure_running', '已保留当前模拟连接；没有进行真实认证');
      return _session!;
    }
    _applyPendingReconnectPolicy(configuration);
    _session = _newSession(configuration, 'authenticated', establishedAt: _now);
    _record('session.ensure_running', '已模拟恢复连接；没有进行真实认证');
    return _session!;
  }

  @override
  Future<SessionSummary> sessionRestart(String sessionId) async {
    final configuration = _requireConfiguration(
      _requireSession(sessionId).configurationId,
    );
    _applyPendingReconnectPolicy(configuration);
    _session = _newSession(configuration, 'authenticated', establishedAt: _now);
    _record('session.restart', '已模拟重新连接；没有进行真实认证');
    return _session!;
  }

  @override
  Future<SessionRemoveResult> sessionRemove(String sessionId) async {
    _requireSession(sessionId);
    _session = null;
    _record('session.remove', '已模拟重置会话');
    return SessionRemoveResult(sessionId: sessionId, status: 'removed');
  }

  @override
  Future<void> close() async {
    _closed = true;
  }

  void _clearSessionFor(String configurationId) {
    if (_session?.configurationId == configurationId) _session = null;
  }

  void _applyPendingReconnectPolicy(ConfigurationSummary configuration) {
    final latest = configuration.autoReconnect;
    if (_sessionAutoReconnect != latest) {
      _sessionSerial++;
      _sessionAutoReconnect = latest;
    }
  }
}

/// The production catalog preview exercises versioned requests as well.
class OfflineCatalogDemoClient extends OfflineDemoClient
    implements SidraviaOverrideClient {
  OfflineCatalogDemoClient({super.now});
}

/// Already-completed memory query: there is no transport or work to cancel.
class _OfflineBusinessQuery implements BusinessQuery {
  _OfflineBusinessQuery(BusinessSnapshot snapshot)
    : result = Future.value(snapshot);
  @override
  final Future<BusinessSnapshot> result;
  @override
  Future<void> cancel() async {}
}

class OfflineDemoBootstrap implements GuiBootstrapper {
  @override
  Future<GuiBootstrapResult> bootstrap() async => GuiBootstrapResult.success(
    GuiBootstrap(
      endpoint: Uri.parse('ws://offline.invalid/ipc'),
      token: 'offline-only',
      productVersion: 'offline-demo',
      buildId: 'offline-demo',
      daemonPid: 1,
      mode: 'desktop',
    ),
  );
}
