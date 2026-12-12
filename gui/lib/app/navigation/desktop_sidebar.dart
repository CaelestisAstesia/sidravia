import 'package:sidravia_gui/shared/widgets/design_ink.dart';
import 'package:sidravia_gui/shared/theme/design_effects.dart';
import 'package:sidravia_gui/shared/widgets/desktop_layout.dart';
import 'package:flutter/material.dart';

import 'app_destination.dart';

class DesktopSidebar extends StatelessWidget {
  const DesktopSidebar({super.key, required this.page, required this.onSelect});
  final AppPage page;
  final ValueChanged<AppPage> onSelect;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    return DecoratedBox(
      decoration: DesignEffects.sidebar(colors),
      child: SizedBox(
        width: DesktopLayout.sidebarWidth,
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(16),
          child: Column(
            children: [
              for (final (target, label, icon) in const [
                (AppPage.home, '仪表盘', Icons.grid_view_rounded),
                (AppPage.configuration, '配置', Icons.layers_outlined),
                (AppPage.settings, '设置', Icons.settings_outlined),
              ]) ...[
                _Destination(
                  label: label,
                  icon: icon,
                  selected: target == page,
                  onTap: () => onSelect(target),
                ),
                const SizedBox(height: 8),
              ],
            ],
          ),
        ),
      ),
    );
  }
}

class _Destination extends StatelessWidget {
  const _Destination({
    required this.label,
    required this.icon,
    required this.selected,
    required this.onTap,
  });
  final String label;
  final IconData icon;
  final bool selected;
  final VoidCallback onTap;
  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    final color = selected ? colors.primary : colors.onSurfaceVariant;
    return Tooltip(
      message: label,
      excludeFromSemantics: true,
      child: Semantics(
        selected: selected,
        button: true,
        child: Material(
          color: selected
              ? (colors.brightness == Brightness.dark
                    ? colors.primary.withValues(alpha: .17)
                    : const Color(0xcfffffff))
              : Colors.transparent,
          borderRadius: BorderRadius.circular(14),
          clipBehavior: Clip.antiAlias,
          child: DesignInk(
            borderRadius: BorderRadius.circular(14),
            onTap: onTap,
            child: Stack(
              alignment: Alignment.centerLeft,
              children: [
                if (selected)
                  Container(
                    width: 3,
                    height: 24,
                    decoration: BoxDecoration(
                      color: color,
                      borderRadius: BorderRadius.circular(2),
                    ),
                  ),
                Container(
                  alignment: Alignment.center,
                  constraints: const BoxConstraints(minHeight: 70),
                  padding: const EdgeInsets.symmetric(vertical: 8),
                  child: Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(icon, color: color, size: 22),
                      const SizedBox(height: 5),
                      Text(
                        label,
                        style: TextStyle(
                          color: color,
                          fontWeight: selected
                              ? FontWeight.w600
                              : FontWeight.w400,
                          fontSize: 13,
                          height: 1.4,
                        ),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
