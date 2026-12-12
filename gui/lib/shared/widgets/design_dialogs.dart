import 'package:flutter/material.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';

import 'design_header.dart';

/// Shared bounded shell. Bodies retain their own scrolling and domain actions.
class DesignDialog extends StatelessWidget {
  const DesignDialog.selection({
    super.key,
    required this.title,
    required this.body,
  }) : actions = const [],
       _information = false;
  const DesignDialog.information({
    super.key,
    required this.title,
    required this.body,
    this.actions = const [],
  }) : _information = true;
  final String title;
  final Widget body;
  final List<Widget> actions;
  final bool _information;

  @override
  Widget build(BuildContext context) => Dialog(
    insetPadding: const EdgeInsets.symmetric(horizontal: 24, vertical: 24),
    child: SizedBox(
      width: _information
          ? DesignMetrics.informationDialogWidth
          : DesignMetrics.dialogWidth,
      child: ConstrainedBox(
        constraints: BoxConstraints(
          maxHeight:
              MediaQuery.sizeOf(context).height *
              DesignMetrics.dialogMaxHeightRatio,
        ),
        child: Padding(
          padding: _information
              ? const EdgeInsets.all(DesignMetrics.dialogPadding)
              : EdgeInsets.zero,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Padding(
                padding: _information
                    ? EdgeInsets.zero
                    : const EdgeInsets.all(DesignMetrics.dialogPadding),
                child: DesignHeader(
                  title: title,
                  titleFontSize: DesignMetrics.dialogTitleFont,
                  actions: actions,
                  onBack: () => Navigator.pop(context),
                  bottomSpacing: _information ? DesignMetrics.dialogPadding : 0,
                ),
              ),
              Flexible(child: body),
            ],
          ),
        ),
      ),
    ),
  );
}

/// Confirmation content and outcomes stay with the caller; platform/theme defaults stay intact.
class DesignConfirmationDialog extends StatelessWidget {
  const DesignConfirmationDialog({
    super.key,
    required this.title,
    this.content,
    required this.actions,
  });
  final Widget title;
  final Widget? content;
  final List<Widget> actions;
  @override
  Widget build(BuildContext context) =>
      AlertDialog(title: title, content: content, actions: actions);
}

Future<bool?> showDesignConfirmation(
  BuildContext context, {
  required Widget title,
  Widget? content,
  bool dangerous = false,
}) => showDialog<bool>(
  context: context,
  builder: (context) => DesignConfirmationDialog(
    title: title,
    content: content,
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context, false),
        child: const Text('取消'),
      ),
      if (dangerous)
        FilledButton(
          style: FilledButton.styleFrom(
            foregroundColor: Theme.of(context).brightness == Brightness.dark
                ? const Color(0xFF35171E)
                : Colors.white,
            backgroundColor: Theme.of(context).brightness == Brightness.dark
                ? const Color(0xFFEEA4AE)
                : const Color(0xFF9C3540),
          ),
          onPressed: () => Navigator.pop(context, true),
          child: const Text('确认'),
        )
      else
        TextButton(
          onPressed: () => Navigator.pop(context, true),
          child: const Text('确认'),
        ),
    ],
  ),
);
