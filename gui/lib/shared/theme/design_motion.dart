import 'package:flutter/material.dart';
import 'package:sidravia_gui/preferences/gui_preferences.dart';

import 'design_metrics.dart';

abstract final class DesignMotion {
  static Duration themeDuration(BuildContext context) =>
      MediaQuery.disableAnimationsOf(context) ||
          MediaQuery.highContrastOf(context) ||
          (GuiPreferencesScope.maybeOf(context)?.reduceMotion ?? false)
      ? Duration.zero
      : kThemeAnimationDuration;

  static bool enabled(BuildContext context) =>
      !DesignMetrics.isTouchPlatform(Theme.of(context).platform) &&
      !MediaQuery.disableAnimationsOf(context) &&
      !(GuiPreferencesScope.maybeOf(context)?.reduceMotion ?? false);

  static Duration duration(BuildContext context) =>
      enabled(context) ? const Duration(milliseconds: 160) : Duration.zero;
}
