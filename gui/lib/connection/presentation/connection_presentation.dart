import 'package:sidravia_gui/connection/state/gui_capabilities.dart';
import 'package:sidravia_gui/connection/state/gui_connection_state.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';

enum HomeTone { success, warning, error, idle }

enum HomeButtonKind { primary, secondary }

enum GuiConnectionActionKind {
  addConfiguration,
  editConfiguration,
  chooseConfiguration,
  start,
  reconnect,
  stop,
  retryIpc,
  startManagedBackend,
  showDetails,
  showSettings,
}

/// Target identity travels with the rendered intent; a later snapshot must not
/// silently redirect a click to another Configuration or Session.
class GuiConnectionAction {
  const GuiConnectionAction(
    this.kind, [
    this.targetId,
    this.generation,
    this.configurationVersion,
  ]);
  final GuiConnectionActionKind kind;
  final String? targetId;
  final int? generation;
  final String? configurationVersion;

  bool matches(GuiConnectionAction other) =>
      kind == other.kind &&
      targetId == other.targetId &&
      generation == other.generation &&
      configurationVersion == other.configurationVersion;
}

class ConnectionPresentation {
  const ConnectionPresentation({
    required this.institution,
    required this.username,
    required this.statusTitle,
    required this.statusDetail,
    required this.statusContext,
    required this.glyph,
    required this.tone,
    required this.primaryLabel,
    required this.secondaryLabel,
    required this.primaryAction,
    required this.secondaryAction,
    required this.primaryEnabled,
    required this.secondaryEnabled,
    required this.primaryKind,
    this.authenticating = false,
    this.issue,
    this.actionError,
    this.networkBinding,
    this.establishedAt,
    this.protocol,
  });
  final String institution,
      username,
      statusTitle,
      statusDetail,
      statusContext,
      glyph;
  final HomeTone tone;
  final String primaryLabel, secondaryLabel;
  final GuiConnectionAction primaryAction, secondaryAction;
  final bool primaryEnabled, secondaryEnabled, authenticating;
  final HomeButtonKind primaryKind;
  final SessionAuthenticationFailure? issue;
  final String? actionError, protocol;
  final SessionNetworkBinding? networkBinding;
  final DateTime? establishedAt;

  static ConnectionPresentation project(
    GuiCapabilities caps, {
    bool sessionNeedsReset = false,
    bool supportsVersionedStart = true,
    int? generation,
    bool managedBackendStopped = false,
    bool serviceStatusOnly = false,
    bool headlessBackendStopped = false,
    String? notice,
    bool suppressStatusHint = false,
    DateTime? now,
  }) {
    final c = caps.configuration;
    final s = caps.retainedSession;
    final previous = caps.snapshot?.configurations;
    final displayed =
        c ??
        (caps.state != GuiConnectionState.ready && previous?.length == 1
            ? previous!.single
            : null);
    final topology = caps.capability;
    final multiple = topology == GuiCapabilityState.multipleConfigurations;
    var title = '未连接', detail = '准备就绪 · 可以开始连接', context = '', glyph = '—';
    var tone = HomeTone.idle;
    var authenticating = false;
    var primaryLabel = '开始连接', secondaryLabel = '更改配置';
    var primary = GuiConnectionAction(
      GuiConnectionActionKind.start,
      c?.id,
      generation,
      c?.version,
    );
    var secondary = GuiConnectionAction(
      GuiConnectionActionKind.editConfiguration,
      c?.id,
    );
    var enabled = caps.canConnect && !sessionNeedsReset;
    var secondaryEnabled = true;
    var kind = HomeButtonKind.primary;
    SessionAuthenticationFailure? issue;
    switch (topology) {
      case GuiCapabilityState.bootstrapping:
        title = '正在连接服务';
        detail = '正在初始化连接服务…';
        glyph = '↻';
        tone = HomeTone.warning;
        enabled = false;
      case GuiCapabilityState.failed:
        title = '服务不可用';
        detail = '暂时无法读取连接状态';
        context = '请重试连接服务';
        glyph = '!';
        tone = HomeTone.error;
      case GuiCapabilityState.stale:
        title = '服务失联';
        detail = '暂时无法确认当前连接状态';
        context = '账号信息来自上次成功读取';
        glyph = '!';
        tone = HomeTone.warning;
      case GuiCapabilityState.unsupported:
        title = serviceStatusOnly ? '上次查询时运行中' : '平台暂不支持';
        detail = serviceStatusOnly ? 'Windows 服务仅支持状态查询' : '此平台暂不支持真实认证';
        if (serviceStatusOnly) secondaryEnabled = false;
        enabled = false;
      case GuiCapabilityState.daemonUnavailable:
        title = '服务不可用';
        detail = '核心服务未运行';
        enabled = false;
        tone = HomeTone.error;
      case GuiCapabilityState.createOnly:
        title = '尚未配置';
        detail = '选择机构并填写账号密码';
        context = '';
        glyph = '+';
        primaryLabel = '添加配置';
        secondaryLabel = '设置';
        primary = const GuiConnectionAction(
          GuiConnectionActionKind.addConfiguration,
        );
        secondary = const GuiConnectionAction(
          GuiConnectionActionKind.showSettings,
        );
        enabled = caps.canCreate;
      case GuiCapabilityState.pendingSessionCleanup ||
          GuiCapabilityState.ambiguousSessions:
        final cleanup = topology == GuiCapabilityState.pendingSessionCleanup;
        title = cleanup ? '旧会话待清理' : '会话关系不明确';
        detail = cleanup ? '移除旧会话后可添加配置' : '检测到当前 GUI 无法管理的会话';
        context = '请前往连接与诊断';
        glyph = '!';
        tone = HomeTone.warning;
        enabled = false;
        secondaryLabel = '连接与诊断';
        secondary = const GuiConnectionAction(
          GuiConnectionActionKind.showDetails,
        );
      case GuiCapabilityState.multipleConfigurations:
      case GuiCapabilityState.manageable:
        if (c == null) {
          detail = '请选择本次要连接的配置';
          primaryLabel = '选择配置';
          primary = const GuiConnectionAction(
            GuiConnectionActionKind.chooseConfiguration,
          );
          enabled =
              supportsVersionedStart &&
              caps.canChooseConfiguration &&
              !sessionNeedsReset;
          secondaryLabel = '设置';
          secondary = const GuiConnectionAction(
            GuiConnectionActionKind.showSettings,
          );
        }
        if (s != null) {
          GuiConnectionAction sessionAction(GuiConnectionActionKind kind) =>
              GuiConnectionAction(kind, s.id, generation);
          switch (s.state) {
            case SessionState.suspended:
              break;
            case SessionState.authenticated:
              title = '已连接';
              detail = _connectedDetail(s, now ?? DateTime.now());
              context = _binding(s);
              glyph = '✓';
              tone = HomeTone.success;
              primaryLabel = '断开连接';
            case SessionState.authenticating:
              authenticating = true;
              title = '正在认证';
              detail = '正在提交认证信息';
              context = '等待认证结果';
              glyph = '↻';
              tone = HomeTone.warning;
              primaryLabel = '取消连接';
            case SessionState.waitingForNetwork:
              title = '无可用网络';
              detail = s.stateReason?.code == 'network_binding_unavailable'
                  ? '指定网卡或 IPv4 地址不可用'
                  : '暂无可用于认证的网络';
              context = s.stateReason?.code == 'network_binding_unavailable'
                  ? '请检查网卡和 IPv4，恢复后自动继续认证'
                  : '网络可用后自动继续认证';
              glyph = '!';
              tone = HomeTone.warning;
              primaryLabel = '取消等待';
              final editBinding =
                  !multiple &&
                  s.stateReason?.code == 'network_binding_unavailable';
              secondaryLabel = editBinding ? '检查网卡设置' : '连接与诊断';
              secondary = editBinding
                  ? GuiConnectionAction(
                      GuiConnectionActionKind.editConfiguration,
                      s.configurationId,
                    )
                  : const GuiConnectionAction(
                      GuiConnectionActionKind.showDetails,
                    );
            case SessionState.waitingBeforeRetry:
              title = '等待重试';
              detail = '认证未成功 · 将自动重试';
              context = '也可立即重试';
              glyph = '↻';
              tone = HomeTone.warning;
              primaryLabel = '立即重试';
              issue = s.lastAuthenticationFailure;
              secondaryLabel = '停止重试';
            case SessionState.blockedByError:
              title = '认证失败';
              detail = '请按下方提示处理后重试';
              context = s.lastAuthenticationFailure?.description ?? '';
              if (s.stateReason?.code == 'protocol_recovery_exhausted') {
                context = '已尝试 3 次自动恢复，请手动重新连接';
              }
              glyph = '×';
              tone = HomeTone.error;
              primaryLabel = '重新连接';
              issue = s.lastAuthenticationFailure;
              if (s.lastAuthenticationFailure?.code == 'credential_invalid' ||
                  s.lastAuthenticationFailure?.code == 'account_expired' ||
                  s.lastAuthenticationFailure?.code == 'account_suspended' ||
                  s.lastAuthenticationFailure?.code == 'account_frozen') {
                secondaryLabel = '检查账号配置';
                secondary = GuiConnectionAction(
                  GuiConnectionActionKind.editConfiguration,
                  s.configurationId,
                );
              }
            case SessionState.stopping:
              title = '正在断开';
              detail = '正在结束认证会话';
              glyph = '↻';
              tone = HomeTone.warning;
              primaryLabel = '正在断开';
              enabled = false;
          }
          switch (s.state) {
            case SessionState.suspended:
              break;
            case SessionState.waitingBeforeRetry:
              primary = sessionAction(GuiConnectionActionKind.reconnect);
              secondary = sessionAction(GuiConnectionActionKind.stop);
              secondaryEnabled = caps.canStop;
            case SessionState.blockedByError:
              primary = sessionAction(GuiConnectionActionKind.reconnect);
              if (multiple) {
                secondaryLabel = '停止会话';
                secondary = sessionAction(GuiConnectionActionKind.stop);
                secondaryEnabled = caps.canStop;
              }
            case SessionState.authenticated ||
                SessionState.authenticating ||
                SessionState.waitingForNetwork:
              primary = sessionAction(GuiConnectionActionKind.stop);
              enabled = caps.canStop;
              kind = HomeButtonKind.secondary;
              secondaryLabel = '连接与诊断';
              secondary = const GuiConnectionAction(
                GuiConnectionActionKind.showDetails,
              );
            case SessionState.stopping:
              primary = sessionAction(GuiConnectionActionKind.stop);
              kind = HomeButtonKind.secondary;
              secondaryLabel = '连接与诊断';
              secondary = const GuiConnectionAction(
                GuiConnectionActionKind.showDetails,
              );
          }
        }
    }
    if (caps.state == GuiConnectionState.failed ||
        caps.state == GuiConnectionState.stale) {
      primary = managedBackendStopped
          ? const GuiConnectionAction(
              GuiConnectionActionKind.startManagedBackend,
            )
          : const GuiConnectionAction(GuiConnectionActionKind.retryIpc);
      primaryLabel = managedBackendStopped ? '启动后台' : '重试连接';
      if (managedBackendStopped || headlessBackendStopped) {
        title = '后台已停止';
        detail = managedBackendStopped ? '启动后台后可以继续连接' : '请先启动原后台，再重试连接';
        context = '';
        secondaryLabel = '连接与诊断';
        secondary = const GuiConnectionAction(
          GuiConnectionActionKind.showDetails,
        );
      }
      enabled = !caps.busy;
    }
    String? error = notice;
    if (error == null && !suppressStatusHint) {
      if (caps.state != GuiConnectionState.ready) {
        error = switch (caps.state) {
          GuiConnectionState.bootstrapping => '正在初始化连接服务…',
          GuiConnectionState.unsupported when serviceStatusOnly => null,
          GuiConnectionState.unsupported => '此平台暂不支持真实认证。',
          GuiConnectionState.failed ||
          GuiConnectionState.stale when headlessBackendStopped => null,
          GuiConnectionState.stale => '连接服务失联，当前信息可能已过期。',
          _ => managedBackendStopped ? null : '连接服务不可用，请重试。',
        };
      } else if (sessionNeedsReset) {
        error = '请先在连接与诊断中移除旧会话。';
      } else if (caps.busy) {
        error = '正在处理操作，请稍候。';
      } else if (!enabled && s?.state != SessionState.stopping) {
        error = caps.connectionDisabledReason;
      }
    }
    final unavailableIdentity = switch (topology) {
      GuiCapabilityState.multipleConfigurations => '连接配置',
      GuiCapabilityState.ambiguousSessions => '会话关系不明确',
      GuiCapabilityState.createOnly => '尚未配置',
      _ => '连接服务',
    };
    final displayName = multiple ? displayed?.displayName : null;
    if (multiple &&
        c != null &&
        caps.snapshot!.configurations.any(
          (other) =>
              other.id != c.id &&
              other.institutionDisplayName == c.institutionDisplayName &&
              other.username == c.username,
        )) {
      context = ['正在使用配置 ${c.id}', if (context.isNotEmpty) context].join('\n');
    }
    return ConnectionPresentation(
      institution: displayed?.institutionDisplayName ?? unavailableIdentity,
      username:
          (displayName?.isNotEmpty == true && displayName != displayed?.username
              ? '$displayName · ${displayed!.username}'
              : displayed?.username) ??
          switch (topology) {
            GuiCapabilityState.createOnly => '点击添加连接配置',
            GuiCapabilityState.multipleConfigurations => '选择用于本次连接的配置',
            _ => '配置状态暂不可用',
          },
      statusTitle: title,
      authenticating: authenticating,
      statusDetail: detail,
      statusContext: context,
      glyph: glyph,
      tone: tone,
      primaryLabel: primaryLabel,
      secondaryLabel: secondaryLabel,
      primaryAction: primary,
      secondaryAction: secondary,
      primaryEnabled: enabled,
      secondaryEnabled: secondaryEnabled,
      primaryKind: kind,
      issue: issue,
      actionError: error,
      protocol: c?.authenticationProtocolId,
      networkBinding:
          s != null &&
              s.state != SessionState.suspended &&
              s.state != SessionState.waitingForNetwork
          ? s.selectedNetworkBinding
          : null,
      establishedAt: s?.state == SessionState.authenticated
          ? s?.authenticationEstablishedAt
          : null,
    );
  }

  static String _connectedDetail(SessionSummary s, DateTime now) {
    final at = s.authenticationEstablishedAt;
    if (at == null) return '认证成功';
    final elapsed = now.difference(at);
    if (elapsed.inMinutes < 1) return '认证成功 · 刚刚连接';
    return '认证成功 · 已连接 ${elapsed.inHours} 小时 ${elapsed.inMinutes % 60} 分钟';
  }

  static String _binding(SessionSummary s) {
    final b = s.selectedNetworkBinding;
    if (b == null) return '网络适配器：暂不可用';
    return b.localIpv4Address.isEmpty
        ? b.displayName
        : '${b.displayName} · ${b.localIpv4Address}';
  }
}
