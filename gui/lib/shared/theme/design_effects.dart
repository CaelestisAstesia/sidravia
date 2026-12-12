import 'package:flutter/material.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';

/// Shared surface effects for groups and controls.
abstract final class DesignEffects {
  static const groupCorners = BorderRadius.all(
    Radius.circular(DesignMetrics.groupRadius),
  );

  static Color cardFill(ColorScheme colors) => colors.surfaceContainer;

  static Color cardShadow(ColorScheme colors) =>
      colors.brightness == Brightness.dark
      ? Colors.black.withValues(alpha: .42)
      : const Color(0xff243954).withValues(alpha: .17);

  static BoxDecoration groupDecoration(ColorScheme colors) {
    final dark = colors.brightness == Brightness.dark;
    final shade = cardShadow(colors);
    return BoxDecoration(
      color: cardFill(colors),
      borderRadius: groupCorners,
      boxShadow: [
        BoxShadow(
          color: shade.withValues(alpha: dark ? .26 : .075),
          blurRadius: 4,
          spreadRadius: -1,
          offset: const Offset(0, 1),
        ),
        BoxShadow(
          color: shade,
          blurRadius: 19,
          spreadRadius: -4,
          offset: const Offset(0, 6),
        ),
      ],
    );
  }

  static BoxDecoration sidebar(ColorScheme colors) {
    final dark = colors.brightness == Brightness.dark;
    return BoxDecoration(
      color: colors.surfaceDim,
      border: Border(
        right: BorderSide(
          color: Colors.white.withValues(alpha: dark ? .09 : .44),
        ),
      ),
    );
  }

  static List<BoxShadow> subtleShadow(ColorScheme colors) => [
    BoxShadow(
      color: colors.shadow.withValues(alpha: .06),
      blurRadius: 4,
      offset: const Offset(0, 1),
    ),
  ];
}
