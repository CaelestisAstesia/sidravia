import 'dart:math' as math;

import 'package:sidravia_gui/shared/theme/design_motion.dart';
import 'package:sidravia_gui/shared/theme/design_effects.dart';
import 'package:sidravia_gui/shared/widgets/desktop_layout.dart';
import 'package:flutter/material.dart';
import 'package:sidravia_gui/connection/presentation/connection_presentation.dart';
import 'package:sidravia_gui/features/home/connection_information_view.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';
import 'package:sidravia_gui/shared/widgets/design_icon_button.dart';
import 'package:sidravia_gui/shared/widgets/design_notice_card.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';
import 'package:sidravia_gui/shared/widgets/feedback_pill.dart';

export 'package:sidravia_gui/connection/presentation/connection_presentation.dart'
    show HomeTone, HomeButtonKind;

part 'desktop_dashboard.dart';

@immutable
class HomeViewData {
  const HomeViewData({
    required this.institution,
    required this.username,
    required this.state,
    required this.detail,
    required this.context,
    required this.tone,
    required this.secondaryLabel,
    required this.primaryLabel,
    required this.primaryKind,
    required this.primaryEnabled,
    required this.onHeader,
    required this.onSettings,
    required this.onSecondary,
    required this.onPrimary,
    this.authenticating = false,
    this.primaryWaiting = false,
    this.secondaryWaiting = false,
    this.signal = HomeSignal.normal,
    this.actionError,
    this.overrideStatus,
    this.overrideWarning = false,
    this.onDismissActionError,
    this.issue,
    this.announcement,
    this.serverMessages,
    this.information,
  });
  final String institution, username, state, detail, context;
  final HomeTone tone;
  final HomeSignal signal;
  final String secondaryLabel, primaryLabel;
  final HomeButtonKind primaryKind;
  final bool primaryEnabled, authenticating, primaryWaiting, secondaryWaiting;
  final VoidCallback onHeader, onSettings;
  final VoidCallback? onSecondary;
  final VoidCallback? onPrimary;
  final String? actionError;
  final String? overrideStatus;
  final bool overrideWarning;
  final VoidCallback? onDismissActionError;
  final SessionAuthenticationFailure? issue;
  final HomeAnnouncementEntry? announcement;
  final Widget? serverMessages, information;
}

@immutable
class HomeAnnouncementEntry {
  const HomeAnnouncementEntry({
    required this.title,
    required this.onOpen,
    this.feedback,
  });
  final String title;
  final String? feedback;
  final VoidCallback onOpen;
}

/// Shared production/preview presentation component. Only [HomeViewData] and
/// callbacks differ between the real controller and the isolated fixture.
class HomeView extends StatelessWidget {
  const HomeView({super.key, required this.data});
  final HomeViewData data;

  @override
  Widget build(BuildContext context) => DesktopLayout.active(context)
      ? _DesktopDashboard(data)
      : DesignPage(
          pageKey: const ValueKey('home-page'),
          maxWidth: 520,
          horizontalPadding: 24,
          children: [
            _HomeHeader(data: data),
            _StatusBlock(data: data),
            _HomeActions(data: data),
            _HomeFeedbackSlot(data: data),
            SizedBox(
              key: const ValueKey('home-divider'),
              height: 1,
              child: ColoredBox(
                color: Theme.of(context).colorScheme.outlineVariant,
              ),
            ),
            const SizedBox(height: 10),
            if (data.announcement != null)
              HomeAnnouncementEntryView(entry: data.announcement!),
            ?data.serverMessages,
          ],
        );
}

class _HomeHeader extends StatelessWidget {
  const _HomeHeader({required this.data});
  final HomeViewData data;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final colors = theme.colorScheme;
    final touch = DesignMetrics.isTouchPlatform(theme.platform);
    final account = Text(
      data.username,
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: TextStyle(
        color: colors.onSurfaceVariant,
        fontSize: 12,
        height: 1.2,
      ),
    );
    final status = data.overrideStatus;
    return Padding(
      padding: DesktopLayout.active(context)
          ? EdgeInsets.zero
          : const EdgeInsets.only(bottom: 20),
      child: Row(
        key: const ValueKey('home-header'),
        children: [
          Expanded(
            child: Tooltip(
              message: '连接配置',
              child: TextButton(
                key: const ValueKey('home-configuration-button'),
                onPressed: data.onHeader,
                style: TextButton.styleFrom(
                  foregroundColor: colors.onSurface,
                  visualDensity: VisualDensity.standard,
                  tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                  alignment: Alignment.centerLeft,
                  padding: const EdgeInsets.symmetric(
                    horizontal: 8,
                    vertical: 3,
                  ),
                  minimumSize: Size(0, touch ? 48 : 42),
                  shape: RoundedRectangleBorder(
                    borderRadius: BorderRadius.circular(10),
                  ),
                ),
                child: Row(
                  children: [
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Text(
                            data.institution,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: const TextStyle(
                              fontSize: 16,
                              fontWeight: FontWeight.w600,
                              height: 1.2,
                            ),
                          ),
                          const SizedBox(height: 2),
                          if (status == null)
                            account
                          else
                            Wrap(
                              spacing: 8,
                              runSpacing: 4,
                              crossAxisAlignment: WrapCrossAlignment.center,
                              children: [
                                account,
                                _overrideBadge(colors, status),
                              ],
                            ),
                        ],
                      ),
                    ),
                    if (!DesktopLayout.active(context)) ...[
                      const SizedBox(width: 6),
                      Icon(
                        Icons.chevron_right,
                        size: 16,
                        color: colors.onSurfaceVariant,
                      ),
                    ],
                  ],
                ),
              ),
            ),
          ),
          if (!DesktopLayout.active(context)) ...[
            const SizedBox(width: 12),
            DesignIconButton(
              key: const ValueKey('home-settings-button'),
              tooltip: '设置',
              onPressed: data.onSettings,
              icon: Icons.settings_outlined,
            ),
          ],
        ],
      ),
    );
  }

  Widget _overrideBadge(ColorScheme colors, String status) {
    final label = switch (status) {
      '已启用自定义协议覆写' => '协议覆写已启用',
      '当前连接使用自定义协议覆写' || '当前会话使用自定义协议覆写' => '当前会话使用协议覆写',
      '已保存自定义协议覆写' => '已保存协议覆写',
      '自定义协议覆写无效' => '协议覆写无效',
      _ => status,
    };
    return Ink(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: ShapeDecoration(
        color: data.overrideWarning
            ? colors.errorContainer
            : colors.primaryContainer,
        shape: const StadiumBorder(),
      ),
      child: Text(
        label,
        style: TextStyle(
          color: data.overrideWarning ? colors.error : colors.primary,
          fontSize: 11,
          fontWeight: FontWeight.w600,
          height: 1.2,
        ),
      ),
    );
  }
}

class _HomeActions extends StatelessWidget {
  const _HomeActions({required this.data});
  final HomeViewData data;
  @override
  Widget build(BuildContext context) {
    final primary = data.primaryKind == HomeButtonKind.primary;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (!DesktopLayout.active(context)) const SizedBox(height: 14),
        Align(
          alignment: Alignment.center,
          child: ConstrainedBox(
            key: const ValueKey('home-actions'),
            constraints: const BoxConstraints(maxWidth: 320),
            child: Row(
              children: [
                Expanded(
                  child: _HomeButton(
                    label: data.secondaryLabel,
                    waiting: data.secondaryWaiting,
                    onPressed: data.onSecondary,
                    primary: false,
                  ),
                ),
                SizedBox(width: 9),
                Expanded(
                  child: _HomeButton(
                    label: data.primaryLabel,
                    waiting: data.primaryWaiting || data.authenticating,
                    onPressed: data.onPrimary,
                    primary: primary,
                  ),
                ),
              ],
            ),
          ),
        ),
      ],
    );
  }
}

/// One fixed home feedback band, including when empty or locally dismissed.
class _HomeFeedbackSlot extends StatefulWidget {
  const _HomeFeedbackSlot({required this.data});
  final HomeViewData data;
  @override
  State<_HomeFeedbackSlot> createState() => _HomeFeedbackSlotState();
}

class _HomeFeedbackSlotState extends State<_HomeFeedbackSlot> {
  String? _dismissedAction, _dismissedAnnouncement;
  @override
  void didUpdateWidget(covariant _HomeFeedbackSlot oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.data.actionError != widget.data.actionError) {
      _dismissedAction = null;
    }
    if (oldWidget.data.announcement?.feedback !=
        widget.data.announcement?.feedback) {
      _dismissedAnnouncement = null;
    }
  }

  @override
  Widget build(BuildContext context) {
    final action = widget.data.actionError;
    final announcement = widget.data.announcement?.feedback;
    final isAction = action != null && action != _dismissedAction;
    final message = isAction
        ? action
        : announcement != _dismissedAnnouncement
        ? announcement
        : null;
    if (message == null && DesktopLayout.active(context)) {
      return const SizedBox.shrink();
    }
    return SizedBox(
      key: const ValueKey('home-feedback-slot'),
      height: 52 * MediaQuery.textScalerOf(context).scale(14) / 14,
      child: Center(
        child: SingleChildScrollView(
          child: message == null
              ? const SizedBox.shrink()
              : FeedbackPill(
                  key: ValueKey(
                    isAction
                        ? 'home-action-feedback'
                        : 'home-announcement-feedback',
                  ),
                  message: message,
                  onDismiss: () {
                    setState(() {
                      if (isAction) _dismissedAction = message;
                      if (!isAction || message == announcement) {
                        _dismissedAnnouncement = message;
                      }
                    });
                    if (isAction) widget.data.onDismissActionError?.call();
                  },
                ),
        ),
      ),
    );
  }
}

class HomeAnnouncementEntryView extends StatelessWidget {
  const HomeAnnouncementEntryView({super.key, required this.entry});
  final HomeAnnouncementEntry entry;
  @override
  Widget build(BuildContext context) => DesignNoticeCard(
    key: const ValueKey('home-notice'),
    child: ListTile(
      onTap: entry.onOpen,
      leading: DesignNoticeCard.leading(context, Icons.campaign_outlined),
      title: Text(
        entry.title.replaceFirst(RegExp(r'^查看'), ''),
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
      ),
      trailing: Icon(
        Icons.chevron_right,
        size: DesignNoticeCard.iconSize,
        color: Theme.of(context).colorScheme.onSurfaceVariant,
      ),
    ),
  );
}

class _HomeButton extends StatelessWidget {
  const _HomeButton({
    required this.label,
    required this.onPressed,
    required this.primary,
    required this.waiting,
  });
  final String label;
  final VoidCallback? onPressed;
  final bool primary, waiting;
  @override
  Widget build(BuildContext context) {
    final style = DesktopLayout.active(context)
        ? const ButtonStyle(
            padding: WidgetStatePropertyAll(
              EdgeInsets.symmetric(horizontal: 8, vertical: 8),
            ),
          )
        : null;
    final text = DelayedActivity(
      active: waiting,
      beside: true,
      child: Text(label, textAlign: TextAlign.center),
    );
    return ConstrainedBox(
      constraints: BoxConstraints(
        minHeight: DesignMetrics.actionTargetSize(Theme.of(context).platform),
      ),
      child: primary
          ? FilledButton(style: style, onPressed: onPressed, child: text)
          : OutlinedButton(style: style, onPressed: onPressed, child: text),
    );
  }
}

class _StatusBlock extends StatelessWidget {
  const _StatusBlock({required this.data});
  final HomeViewData data;
  @override
  Widget build(BuildContext context) {
    return ConstrainedBox(
      key: const ValueKey('home-status'),
      constraints: BoxConstraints(
        minHeight: 184 * MediaQuery.textScalerOf(context).scale(14) / 14,
      ),
      child: Padding(
        padding: const EdgeInsets.only(top: 8, left: 8, right: 8),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            _StatusLabel(
              title: data.state,
              tone: data.tone,
              authenticating: data.authenticating,
            ),
            const SizedBox(height: 16),
            ConstrainedBox(
              constraints: BoxConstraints(
                minHeight:
                    100 * MediaQuery.textScalerOf(context).scale(14) / 14,
              ),
              child: Center(
                child:
                    data.information ??
                    ConnectionInformationView(
                      detailText: data.detail,
                      contextText: data.context,
                      issue: data.issue,
                    ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Reserve the same status slot across state changes, even when text wraps.
class _StatusLabel extends StatelessWidget {
  const _StatusLabel({
    required this.title,
    required this.tone,
    required this.authenticating,
    this.signal = HomeSignal.normal,
  });

  final String title;
  final HomeTone tone;
  final bool authenticating;
  final HomeSignal signal;
  static const titles = [
    '未连接',
    '已连接',
    '正在认证',
    '无可用网络',
    '等待重试',
    '认证失败',
    '正在断开',
    '尚未配置',
    '正在连接服务',
    '后台服务不可用',
    '与后台的连接已中断',
    '平台暂不支持',
    '旧会话待清理',
    '无法确定当前会话',
    '后台已停止',
  ];

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, constraints) {
      final theme = Theme.of(context);
      final scheme = theme.colorScheme;
      final (icon, color) = authenticating || signal == HomeSignal.starting
          ? (Icons.autorenew_rounded, scheme.primary)
          : switch (tone) {
              HomeTone.success => (
                Icons.check_circle_outline_rounded,
                theme.brightness == Brightness.dark
                    ? AppColors.successDark
                    : AppColors.success,
              ),
              HomeTone.warning => (Icons.schedule_rounded, scheme.tertiary),
              HomeTone.error => (Icons.error_outline_rounded, scheme.error),
              HomeTone.idle => (Icons.circle_outlined, scheme.onSurfaceVariant),
            };
      final style = theme.textTheme.titleMedium!.copyWith(
        fontSize: 30,
        height: 1.25,
        fontWeight: FontWeight.w600,
        color: color,
      );
      final scaler = MediaQuery.textScalerOf(context);
      if (DesktopLayout.active(context)) {
        return Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            ExcludeSemantics(
              child: DelayedActivity(
                active: signal == HomeSignal.starting,
                size: 26,
                child: TweenAnimationBuilder<double>(
                  key: ValueKey((signal, authenticating)),
                  tween: Tween(
                    begin: authenticating || signal == HomeSignal.starting
                        ? -.5
                        : 0,
                    end: 0,
                  ),
                  duration: DesignMotion.enabled(context)
                      ? const Duration(milliseconds: 420)
                      : Duration.zero,
                  curve: Curves.easeOut,
                  builder: (_, turns, child) => Transform.rotate(
                    angle: turns * 2 * math.pi,
                    child: child,
                  ),
                  child: Icon(
                    switch (signal) {
                      HomeSignal.backend => Icons.link_off_rounded,
                      HomeSignal.retry => Icons.update_rounded,
                      HomeSignal.offline => Icons.wifi_off_rounded,
                      _ => icon,
                    },
                    color: color,
                    size: 34,
                  ),
                ),
              ),
            ),
            const SizedBox(width: 12),
            Flexible(
              child: Semantics(
                liveRegion: true,
                child: Text(title, style: style.copyWith(fontSize: 27)),
              ),
            ),
          ],
        );
      }
      final iconSize = scaler.scale(22);
      const gap = 8.0;
      final labels = {...titles, title};
      final textWidth = (constraints.maxWidth - iconSize - gap).clamp(
        1.0,
        double.infinity,
      );
      double height = iconSize;
      for (final label in labels) {
        final painter = TextPainter(
          text: TextSpan(text: label, style: style),
          textScaler: scaler,
          textDirection: Directionality.of(context),
        )..layout(maxWidth: textWidth);
        if (painter.height > height) height = painter.height;
        painter.dispose();
      }
      return SizedBox(
        key: const ValueKey('home-mark'),
        width: constraints.maxWidth,
        height: (height + 12).clamp(50.0, double.infinity),
        child: Center(
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              ExcludeSemantics(
                child: DelayedActivity(
                  active: signal == HomeSignal.starting,
                  size: iconSize,
                  child: Icon(icon, color: color, size: iconSize),
                ),
              ),
              const SizedBox(width: gap),
              Flexible(
                child: Text(title, style: style, textAlign: TextAlign.center),
              ),
            ],
          ),
        ),
      );
    },
  );
}
