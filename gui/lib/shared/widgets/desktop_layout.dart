import 'package:flutter/material.dart';

import '../theme/design_metrics.dart';
import 'design_page.dart';

/// Only the application shell opts its pages into the desktop workspace.
class DesktopLayout extends InheritedWidget {
  const DesktopLayout({super.key, required this.enabled, required super.child});
  final bool enabled;
  static const sidebarWidth = 164.0;
  static bool active(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<DesktopLayout>()?.enabled ??
      false;

  static bool fits(BuildContext context, double width) =>
      !DesignMetrics.isTouchPlatform(Theme.of(context).platform) &&
      width >= 760 &&
      width >= 480 + MediaQuery.textScalerOf(context).scale(280);

  @override
  bool updateShouldNotify(DesktopLayout oldWidget) =>
      enabled != oldWidget.enabled;
}

class DesktopPage extends StatelessWidget {
  const DesktopPage({
    super.key,
    required this.title,
    required this.children,
    this.action,
  });
  final String title;
  final List<Widget> children;
  final Widget? action;

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, box) => DesignPage(
      maxWidth: (1040 + (box.maxWidth - 1100) * .4).clamp(1040.0, 1240.0),
      horizontalPadding: (16 + (box.maxWidth - 596) / 12).clamp(16.0, 26.0),
      children: [
        ConstrainedBox(
          constraints: const BoxConstraints(minHeight: 42),
          child: Row(
            children: [
              Expanded(
                child: Text(
                  title,
                  style: const TextStyle(
                    fontWeight: FontWeight.w700,
                    fontSize: 24,
                    height: 1.3,
                  ),
                ),
              ),
              ?action,
            ],
          ),
        ),
        const SizedBox(height: 16),
        ...children,
      ],
    ),
  );
}
