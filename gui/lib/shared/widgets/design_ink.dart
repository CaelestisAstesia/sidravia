import 'package:flutter/material.dart';

import '../theme/design_metrics.dart';

/// Keep Flutter's activation and focus handling. Paint desktop feedback above
/// opaque children (notably the switch track) without changing their bounds.
class DesignInk extends StatefulWidget {
  const DesignInk({
    super.key,
    required this.onTap,
    required this.child,
    this.borderRadius = BorderRadius.zero,
    this.hoverColor,
    this.feedbackColor,
  });
  final VoidCallback? onTap;
  final Widget child;
  final BorderRadius borderRadius;
  final Color? hoverColor;
  final Color? feedbackColor;

  @override
  State<DesignInk> createState() => _DesignInkState();
}

class _DesignInkState extends State<DesignInk> {
  final _states = WidgetStatesController();

  @override
  void dispose() {
    _states.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    if (DesignMetrics.isTouchPlatform(theme.platform)) {
      return InkWell(
        onTap: widget.onTap,
        borderRadius: widget.borderRadius,
        hoverColor: widget.hoverColor,
        child: widget.child,
      );
    }
    final accent = widget.feedbackColor ?? theme.colorScheme.primary;
    return InkWell(
      statesController: _states,
      onTap: widget.onTap,
      borderRadius: widget.borderRadius,
      overlayColor: const WidgetStatePropertyAll(Colors.transparent),
      splashFactory: NoSplash.splashFactory,
      child: ValueListenableBuilder(
        valueListenable: _states,
        child: widget.child,
        builder: (context, states, child) {
          final enabled = widget.onTap != null;
          final focus = enabled && states.contains(WidgetState.focused);
          final pressed = enabled && states.contains(WidgetState.pressed);
          final hovered = enabled && states.contains(WidgetState.hovered);
          // Group clips can cut through a square row at either end.
          final inset = focus && widget.borderRadius == BorderRadius.zero;
          final border = focus ? Border.all(color: accent, width: 2) : null;
          return DecoratedBox(
            position: DecorationPosition.foreground,
            decoration: BoxDecoration(
              borderRadius: widget.borderRadius,
              color: pressed || hovered
                  ? accent.withValues(alpha: pressed ? .16 : .07)
                  : null,
              border: inset ? null : border,
            ),
            child: Stack(
              fit: StackFit.passthrough,
              children: [
                child!,
                if (inset)
                  Positioned.fill(
                    child: IgnorePointer(
                      child: Container(
                        margin: const EdgeInsets.all(4),
                        decoration: BoxDecoration(
                          borderRadius: BorderRadius.circular(
                            DesignMetrics.groupRadius - 4,
                          ),
                          border: border,
                        ),
                      ),
                    ),
                  ),
              ],
            ),
          );
        },
      ),
    );
  }
}
