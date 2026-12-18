import 'package:sidravia_gui/shared/widgets/desktop_layout.dart';
import 'package:flutter/material.dart';
import 'package:sidravia_gui/shared/theme/design_effects.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';

/// Shared surface and row styling for home information entries.
class DesignNoticeCard extends StatelessWidget {
  const DesignNoticeCard({super.key, required this.child});

  final Widget child;
  static const iconSize = 16.0;

  static Widget leading(BuildContext context, IconData icon) {
    if (!DesktopLayout.active(context)) return Icon(icon, size: iconSize);
    final colors = Theme.of(context).colorScheme;
    return Container(
      width: 36,
      height: 36,
      decoration: BoxDecoration(
        color: colors.onSurface.withValues(alpha: .055),
        borderRadius: BorderRadius.circular(11),
      ),
      child: Icon(icon, size: 18, color: colors.onSurface),
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final colors = theme.colorScheme;
    return DecoratedBox(
      decoration: DesignEffects.groupDecoration(colors),
      child: Material(
        type: MaterialType.transparency,
        borderRadius: DesignEffects.groupCorners,
        clipBehavior: Clip.antiAlias,
        child: ListTileTheme.merge(
          contentPadding: const EdgeInsets.symmetric(
            horizontal: DesignMetrics.formInset,
          ),
          horizontalTitleGap: DesktopLayout.active(context) ? 16 : 8,
          minLeadingWidth: iconSize,
          minVerticalPadding: 10,
          minTileHeight: DesktopLayout.active(context)
              ? 74
              : DesignMetrics.touchTarget,
          titleTextStyle: theme.textTheme.bodyMedium!.copyWith(
            color: colors.onSurface,
            fontWeight: FontWeight.w600,
          ),
          iconColor: colors.onSurface,
          child: child,
        ),
      ),
    );
  }
}
