import 'package:sidravia_gui/shared/widgets/desktop_layout.dart';
import 'package:flutter/material.dart';
import 'package:sidravia_gui/shared/theme/design_effects.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';
import 'package:sidravia_gui/business/business_controller.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';

/// One centered group for the actual network binding and optional login values.
class ConnectionInformationView extends StatelessWidget {
  const ConnectionInformationView({
    super.key,
    this.controller,
    this.desktopNotices = const [],
    this.contextText = '',
    this.detailText = '',
    this.issue,
    this.networkBinding,
    this.establishedAt,
    this.duration,
  });
  final List<Widget> desktopNotices;
  final BusinessController? controller;
  final String contextText, detailText;
  final SessionAuthenticationFailure? issue;
  final SessionNetworkBinding? networkBinding;
  final DateTime? establishedAt;
  final String? duration;
  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: controller ?? const AlwaysStoppedAnimation(0),
    builder: (context, _) {
      final data = controller?.snapshot;
      final stats = data?.statistics;
      final traffic = stats?.trafficBytes;
      final balance = stats?.balanceCents;
      final lines = <String>{
        if (issue == null && detailText.isNotEmpty) detailText,
        if (issue != null) issue!.description,
        if (issue != null) issue!.handlingRecommendation,
        if (contextText.isNotEmpty && contextText != issue?.description)
          contextText,
      }.toList();
      final binding = networkBinding;
      final connectedAt = establishedAt;
      final hasConnection = binding != null || connectedAt != null;
      final supported = data?.statisticsSupported == true;
      final previousStatistics =
          controller?.stale == true || data?.current == false;
      final theme = Theme.of(context);
      final messages = [
        for (var i = 0; i < lines.length; i++) ...[
          if (i > 0) const SizedBox(height: 8),
          Text(
            shortUiText(lines[i]),
            key: lines[i] == contextText
                ? const ValueKey('home-context')
                : null,
            textAlign: TextAlign.center,
            style: theme.textTheme.bodySmall!.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
        ],
      ];
      final fields = <_InformationLine>[
        if (binding != null) ...[
          if (binding.displayName.isNotEmpty)
            _InformationLine('网卡', binding.displayName),
          if (binding.localIpv4Address.isNotEmpty)
            _InformationLine('IPv4 地址', binding.localIpv4Address),
        ],
        if (connectedAt != null)
          _InformationLine(
            '连接时间',
            connectedAt.toLocal().toString().split('.').first,
          ),
        if (duration case final duration?) _InformationLine('连接时长', duration),
      ];
      final metrics = <_InformationLine>[
        _InformationLine(
          '历史计费流量',
          traffic == null
              ? null
              : '${(traffic / (1024 * 1024)).toStringAsFixed(2)} MiB',
        ),
        _InformationLine(
          '余额',
          balance == null ? null : '${(balance / 100).toStringAsFixed(2)} 元',
        ),
      ];
      final heading = previousStatistics && (traffic != null || balance != null)
          ? '账户统计 · 上次数据'
          : '账户统计';
      if (DesktopLayout.active(context)) {
        final right = Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (supported) ...[
              _Panel(heading, [
                const SizedBox(height: 14),
                if (traffic == null && balance == null)
                  const Text('暂无计费数据')
                else
                  LayoutBuilder(
                    builder: (context, c) {
                      final tiles = metrics
                          .map((m) => _Metric(m, compact: c.maxWidth < 280))
                          .toList();
                      return c.maxWidth <
                              MediaQuery.textScalerOf(context).scale(218)
                          ? Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                tiles.first,
                                const SizedBox(height: 10),
                                tiles.last,
                              ],
                            )
                          : Row(
                              children: [
                                Expanded(child: tiles.first),
                                const SizedBox(width: 10),
                                Expanded(child: tiles.last),
                              ],
                            );
                    },
                  ),
              ]),
              const SizedBox(height: 14),
            ],
            ...desktopNotices,
          ],
        );
        final paired = !supported && fields.length == 4;
        final left = _Panel('连接信息', [
          const SizedBox(height: 8),
          if (paired)
            LayoutBuilder(
              builder: (context, box) {
                final split =
                    box.maxWidth >= MediaQuery.textScalerOf(context).scale(500);
                return Column(
                  children: [
                    for (var i = 0; i < fields.length; i += split ? 2 : 1) ...[
                      if (i > 0) const Divider(height: 0, thickness: 0),
                      ConstrainedBox(
                        constraints: const BoxConstraints(minHeight: 56),
                        child: Row(
                          children: [
                            Expanded(child: fields[i]),
                            if (split) ...[
                              const SizedBox(
                                width: 40,
                                height: 20,
                                child: VerticalDivider(thickness: 0),
                              ),
                              Expanded(child: fields[i + 1]),
                            ],
                          ],
                        ),
                      ),
                    ],
                  ],
                );
              },
            )
          else
            for (final field in fields) ...[
              if (field != fields.first) const Divider(height: 0, thickness: 0),
              ConstrainedBox(
                constraints: const BoxConstraints(minHeight: 68),
                child: Center(child: field),
              ),
            ],
        ]);
        return Column(
          key: const ValueKey('connection-information'),
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            ...messages,
            if (messages.isNotEmpty) const SizedBox(height: 12),
            if (fields.isEmpty)
              right
            else
              LayoutBuilder(
                builder: (context, c) =>
                    !supported ||
                        c.maxWidth < MediaQuery.textScalerOf(context).scale(554)
                    ? Column(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [left, const SizedBox(height: 16), right],
                      )
                    : Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Expanded(flex: 109, child: left),
                          const SizedBox(width: 16),
                          Expanded(flex: 100, child: right),
                        ],
                      ),
              ),
          ],
        );
      }
      return Column(
        key: const ValueKey('connection-information'),
        mainAxisSize: MainAxisSize.min,
        children: [
          ...messages,
          if (hasConnection || supported) ...[
            if (messages.isNotEmpty) const SizedBox(height: 8),
            DecoratedBox(
              decoration: DesignEffects.groupDecoration(theme.colorScheme),
              child: LayoutBuilder(
                builder: (context, constraints) => Padding(
                  padding: EdgeInsets.symmetric(
                    horizontal:
                        constraints.maxWidth <= 256 &&
                            MediaQuery.textScalerOf(context).scale(12) > 18
                        ? 6
                        : 16,
                    vertical: 12,
                  ),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(
                        '连接信息',
                        style: theme.textTheme.bodyMedium!.copyWith(
                          fontWeight: FontWeight.w600,
                        ),
                      ),
                      const SizedBox(height: 4),
                      ...fields,
                      if (supported) ...[
                        if (hasConnection)
                          const Divider(height: 12, thickness: 0),
                        Text(
                          heading,
                          style: theme.textTheme.bodySmall!.copyWith(
                            color: theme.colorScheme.onSurfaceVariant,
                          ),
                        ),
                        if (traffic == null && balance == null)
                          Text(
                            '暂无计费数据',
                            style: theme.textTheme.bodySmall!.copyWith(
                              color: theme.colorScheme.onSurfaceVariant,
                            ),
                          )
                        else ...[
                          ...metrics,
                        ],
                      ],
                    ],
                  ),
                ),
              ),
            ),
          ],
        ],
      );
    },
  );
}

class _InformationLine extends StatelessWidget {
  const _InformationLine(this.label, this.value);

  final String label;
  final String? value;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final base = DesktopLayout.active(context)
        ? theme.textTheme.bodyMedium!
        : theme.textTheme.bodySmall!;
    final labelStyle = base.copyWith(color: theme.colorScheme.onSurfaceVariant);
    final valueStyle = base.copyWith(
      fontWeight: FontWeight.w500,
      fontFeatures: const [FontFeature.tabularFigures()],
      color: value == null ? theme.colorScheme.onSurfaceVariant : null,
    );
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 2),
      child: LayoutBuilder(
        builder: (context, constraints) {
          final text = value ?? '暂无数据';
          final labelView = Text(label, style: labelStyle);
          final valueView = Text(
            text,
            textAlign: TextAlign.end,
            style: valueStyle,
          );
          double widthOf(String string, TextStyle style) {
            final painter = TextPainter(
              text: TextSpan(
                text: string,
                style: DefaultTextStyle.of(context).style.merge(style),
              ),
              textDirection: Directionality.of(context),
              textScaler: MediaQuery.textScalerOf(context),
            )..layout();
            final width = painter.width;
            painter.dispose();
            return width;
          }

          if (widthOf(label, labelStyle) + widthOf(text, valueStyle) + 8 >
              constraints.maxWidth) {
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [labelView, valueView],
            );
          }
          return Row(
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            crossAxisAlignment: CrossAxisAlignment.baseline,
            textBaseline: TextBaseline.ideographic,
            children: [labelView, const SizedBox(width: 8), valueView],
          );
        },
      ),
    );
  }
}

class _Panel extends StatelessWidget {
  const _Panel(this.title, this.children);
  final String title;
  final List<Widget> children;
  @override
  Widget build(BuildContext context) => DecoratedBox(
    decoration: DesignEffects.groupDecoration(Theme.of(context).colorScheme),
    child: Padding(
      padding: const EdgeInsets.all(20),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            title,
            style: const TextStyle(
              fontWeight: FontWeight.w600,
              fontSize: 15,
              height: 1.6,
            ),
          ),
          ...children,
        ],
      ),
    ),
  );
}

class _Metric extends StatelessWidget {
  const _Metric(this.line, {required this.compact});
  final bool compact;
  final _InformationLine line;
  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    final parts = line.value?.split(' ');
    return Container(
      constraints: const BoxConstraints(minHeight: 90),
      alignment: Alignment.centerLeft,
      padding: EdgeInsets.all(compact ? 8 : 12),
      decoration: BoxDecoration(
        color: colors.onSurface.withValues(alpha: .055),
        borderRadius: BorderRadius.circular(12),
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            line.label,
            style: TextStyle(color: colors.onSurfaceVariant, fontSize: 12),
          ),
          const SizedBox(height: 6),
          if (parts == null)
            const Text('暂无数据')
          else
            Text.rich(
              TextSpan(
                children: [
                  TextSpan(
                    text: parts.first,
                    style: TextStyle(
                      fontSize: compact ? 17 : 22,
                      fontWeight: FontWeight.w700,
                    ),
                  ),
                  TextSpan(
                    text: ' ${parts.last}',
                    style: TextStyle(
                      fontSize: 12,
                      color: colors.onSurfaceVariant,
                    ),
                  ),
                ],
              ),
            ),
        ],
      ),
    );
  }
}
