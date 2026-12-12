import 'package:sidravia_gui/connection/state/gui_connection_state.dart';
import 'package:sidravia_gui/connection/state/gui_snapshot.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';

/// Connection actions require one unambiguous Configuration/Session relationship.
/// Versioned configuration edits resolve their own target independently.
enum GuiCapabilityState {
  bootstrapping,
  stale,
  failed,
  unsupported,
  daemonUnavailable,
  createOnly,
  manageable,
  multipleConfigurations,
  pendingSessionCleanup,
  ambiguousSessions,
}

class GuiCapabilities {
  const GuiCapabilities({
    required this.state,
    required this.snapshot,
    required this.busy,
    this.outdatedSessionId,
  });

  final GuiConnectionState state;
  final GuiSnapshot? snapshot;
  final bool busy;
  final String? outdatedSessionId;

  bool get isReady => state == GuiConnectionState.ready && snapshot != null;

  bool get catalogReady => isReady && snapshot!.daemon.status == 'running';

  OrdinaryAutomation? get ordinaryAutomation =>
      catalogReady ? snapshot!.ordinaryAutomation : null;

  ConfigurationSummary? get selectedConfiguration {
    final id = ordinaryAutomation?.selectedConfigurationId;
    if (id == null) return null;
    return snapshot!.configurations.where((c) => c.id == id).singleOrNull;
  }

  bool get canSetOrdinaryAutomation => ordinaryAutomation != null && !busy;

  // Suspended sessions are retained for resume and diagnostics.
  Iterable<SessionSummary> get activeSessions =>
      snapshot?.sessions.where((s) => s.state != SessionState.suspended) ??
      const [];

  GuiCapabilityState get capability {
    if (!isReady) {
      return switch (state) {
        GuiConnectionState.bootstrapping => GuiCapabilityState.bootstrapping,
        GuiConnectionState.stale => GuiCapabilityState.stale,
        GuiConnectionState.failed => GuiCapabilityState.failed,
        GuiConnectionState.unsupported => GuiCapabilityState.unsupported,
        GuiConnectionState.ready => GuiCapabilityState.stale,
      };
    }
    if (snapshot!.daemon.status != 'running') {
      return GuiCapabilityState.daemonUnavailable;
    }
    final configurations = snapshot!.configurations;
    final sessions = snapshot!.sessions;
    if (configurations.isEmpty) {
      if (sessions.isEmpty) return GuiCapabilityState.createOnly;
      if (sessions.length == 1 && sessions.single.cleanupRequired) {
        return GuiCapabilityState.pendingSessionCleanup;
      }
      return GuiCapabilityState.ambiguousSessions;
    }
    if (activeSessions.length > 1 ||
        activeSessions.any(
          (s) => !configurations.any((c) => c.id == s.configurationId),
        )) {
      return GuiCapabilityState.ambiguousSessions;
    }
    return configurations.length > 1
        ? GuiCapabilityState.multipleConfigurations
        : GuiCapabilityState.manageable;
  }

  bool get canCreate =>
      !busy &&
      (capability == GuiCapabilityState.createOnly ||
          capability == GuiCapabilityState.manageable ||
          capability == GuiCapabilityState.multipleConfigurations);

  bool get canManage => capability == GuiCapabilityState.manageable && !busy;

  bool get canEditAutoLogin => canManage;

  bool get canEditAutoReconnect => canManage;

  bool get canDeleteConfiguration =>
      canManage && configuration!.version?.isNotEmpty == true;

  bool get canResetSession => resettableSession != null;

  SessionSummary? get resettableSession {
    if (busy) return null;
    if (capability == GuiCapabilityState.pendingSessionCleanup) {
      return snapshot!.sessions.single;
    }
    if (!catalogReady) return null;
    final cleanup = snapshot!.sessions.where(
      (s) => s.cleanupRequired || s.id == outdatedSessionId,
    );
    if (cleanup.isNotEmpty) return cleanup.singleOrNull;
    return retainedSession;
  }

  ConfigurationSummary? editableTarget(String id) {
    if (capability == GuiCapabilityState.manageable) {
      return configuration?.id == id ? configuration : null;
    }
    if (!isReady || snapshot!.daemon.status != 'running') return null;
    final matches = snapshot!.configurations.where((item) => item.id == id);
    if (matches.length != 1 || matches.single.version?.isNotEmpty != true) {
      return null;
    }
    return matches.single;
  }

  bool matchesConfiguration(String id) => canManage && configuration?.id == id;

  bool matchesSession(String id) => !busy && retainedSession?.id == id;

  bool get canChooseConfiguration =>
      !busy &&
      capability == GuiCapabilityState.multipleConfigurations &&
      activeSessions.isEmpty &&
      !snapshot!.sessions.any((s) => s.cleanupRequired);

  bool canStartConfiguration(ConfigurationSummary target) =>
      !busy &&
      (capability == GuiCapabilityState.manageable || canChooseConfiguration) &&
      activeSessions.isEmpty &&
      !snapshot!.sessions.any((s) => s.cleanupRequired) &&
      configurationProblem(target) == null;

  bool canSaveAndConnect(String? targetId) =>
      !busy &&
      catalogReady &&
      (capability == GuiCapabilityState.createOnly ||
          capability == GuiCapabilityState.manageable ||
          capability == GuiCapabilityState.multipleConfigurations) &&
      !snapshot!.sessions.any((s) => s.cleanupRequired) &&
      activeSessions.every(
        (s) =>
            targetId != null &&
            s.configurationId == targetId &&
            s.state != SessionState.stopping,
      );

  bool get canConnect {
    final target = configuration;
    return target != null &&
        !busy &&
        !snapshot!.sessions.any((s) => s.cleanupRequired) &&
        retainedSession?.state != SessionState.stopping &&
        configurationProblem(target) == null;
  }

  bool get canStop =>
      !busy &&
      retainedSession != null &&
      retainedSession!.state != SessionState.suspended &&
      retainedSession!.state != SessionState.stopping;

  static String? configurationProblem(ConfigurationSummary target) {
    if (target.runtimeAvailability !=
        ConfigurationRuntimeAvailability.available) {
      return '机构配置或认证协议不可用，请检查连接配置。';
    }
    if (!target.credentialStored) return '请先保存连接凭据。';
    return null;
  }

  String? get connectionDisabledReason {
    if (catalogReady && snapshot!.sessions.any((s) => s.cleanupRequired)) {
      return '旧会话清理未完成，请先移除旧会话。';
    }
    final target = configuration;
    return target == null
        ? settingsDisabledReason
        : configurationProblem(target);
  }

  String? get settingsDisabledReason {
    if (busy) return '正在处理操作，请稍后修改连接设置。';
    return switch (capability) {
      GuiCapabilityState.manageable => null,
      GuiCapabilityState.unsupported => '当前平台暂不支持连接设置。',
      GuiCapabilityState.bootstrapping ||
      GuiCapabilityState.stale ||
      GuiCapabilityState.failed => '暂时无法与后台通信，无法修改连接设置。',
      GuiCapabilityState.daemonUnavailable => '后台服务未运行，暂时无法修改连接设置。',
      GuiCapabilityState.createOnly => '请先添加连接配置',
      GuiCapabilityState.multipleConfigurations => null,
      GuiCapabilityState.pendingSessionCleanup => '请先在「连接与诊断」中移除旧会话。',
      GuiCapabilityState.ambiguousSessions => '配置或会话关系不明确，暂时无法修改连接设置。',
    };
  }

  String get configurationDescription => switch (capability) {
    GuiCapabilityState.manageable =>
      '${configuration!.institutionDisplayName} · ${configuration!.username}',
    GuiCapabilityState.createOnly => '尚未配置 · 立即添加',
    GuiCapabilityState.multipleConfigurations => '管理已保存的连接配置',
    GuiCapabilityState.pendingSessionCleanup => '旧会话待清理',
    GuiCapabilityState.ambiguousSessions => '无法确定当前会话 · 查看「连接与诊断」',
    _ => '配置状态暂不可用',
  };

  ConfigurationSummary? get configuration {
    if (capability == GuiCapabilityState.manageable) {
      return snapshot!.configurations.single;
    }
    if (capability != GuiCapabilityState.multipleConfigurations) return null;
    final id = activeSessions.singleOrNull?.configurationId;
    return snapshot!.configurations.where((c) => c.id == id).singleOrNull;
  }

  SessionSummary? get retainedSession {
    final target = configuration;
    if (target == null) return null;
    return activeSessions.singleOrNull ??
        snapshot!.sessions
            .where((s) => s.configurationId == target.id)
            .singleOrNull;
  }
}
