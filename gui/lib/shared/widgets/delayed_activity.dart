import 'dart:async';

import 'package:flutter/material.dart';
import 'package:sidravia_gui/preferences/gui_preferences.dart';

/// Retain the original footprint and accessible label while waiting.
/// Keep actionable text (such as Cancel) visible beside the indicator.
class DelayedActivity extends StatefulWidget {
  const DelayedActivity({
    super.key,
    required this.active,
    required this.child,
    this.beside = false,
    this.size = 15,
  });

  final bool active, beside;
  final double size;
  final Widget child;

  @override
  State<DelayedActivity> createState() => _DelayedActivityState();
}

class _DelayedActivityState extends State<DelayedActivity> {
  Timer? _timer;
  bool _visible = false;

  @override
  void initState() {
    super.initState();
    _update();
  }

  @override
  void didUpdateWidget(DelayedActivity oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.active != widget.active) _update();
  }

  void _update() {
    _timer?.cancel();
    _visible = false;
    if (widget.active) {
      _timer = Timer(const Duration(milliseconds: 300), () {
        setState(() => _visible = true);
      });
    }
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (!_visible ||
        ModalRoute.isCurrentOf(context) == false ||
        MediaQuery.disableAnimationsOf(context) ||
        (GuiPreferencesScope.maybeOf(context)?.reduceMotion ?? false)) {
      return widget.child;
    }
    final ring = ExcludeSemantics(
      child: SizedBox.square(
        dimension: widget.size,
        child: CircularProgressIndicator(
          strokeWidth: 2,
          color: Theme.of(context).colorScheme.primary,
        ),
      ),
    );
    if (widget.beside) {
      return Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          ring,
          const SizedBox(width: 6),
          Flexible(child: widget.child),
        ],
      );
    }
    return Stack(
      alignment: Alignment.center,
      children: [
        Opacity(opacity: 0, alwaysIncludeSemantics: true, child: widget.child),
        Positioned.fill(child: Center(child: ring)),
      ],
    );
  }
}
