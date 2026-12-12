import 'package:sidravia_gui/shared/theme/design_motion.dart';

import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';

import 'design_dialogs.dart';
import 'design_form_row.dart';

class DesignChoiceOption<T> {
  const DesignChoiceOption(
    this.value,
    this.label, {
    this.subtitle,
    this.swatch,
    this.enabled = true,
  });

  final T value;
  final String label;
  final String? subtitle;
  final Color? swatch;
  final bool enabled;
}

/// A controlled single selection. Desktop anchors to the existing trigger;
/// Android and iOS present the same options in a scrollable selection dialog.
class DesignChoice<T> extends StatefulWidget {
  const DesignChoice({
    super.key,
    required this.title,
    required this.value,
    required this.options,
    required this.onChanged,
    required this.trigger,
    this.menuWidth,
    this.alignToEnd = false,
  });

  final String title;
  final T? value;
  final List<DesignChoiceOption<T>> options;
  final ValueChanged<T>? onChanged;
  final Widget Function(VoidCallback? onOpen) trigger;
  final double? menuWidth;
  final bool alignToEnd;

  @override
  State<DesignChoice<T>> createState() => _DesignChoiceState<T>();
}

class _DesignChoiceState<T> extends State<DesignChoice<T>> {
  @override
  Widget build(BuildContext context) {
    final choice = widget;
    final onChanged = choice.onChanged;
    if (onChanged == null) return choice.trigger(null);
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final touch = DesignMetrics.isTouchPlatform(theme.platform);
    Widget optionLabel(DesignChoiceOption<T> option) => Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        DesignSwatchLabel(
          color: option.swatch,
          child: Text(
            option.label,
            style: const TextStyle(
              fontSize: DesignMetrics.bodyFont,
              height: 1.35,
            ),
          ),
        ),
        if (option.subtitle case final subtitle?)
          Text(
            subtitle,
            style: TextStyle(
              fontSize: DesignMetrics.captionFont,
              height: 1.35,
              color: scheme.onSurfaceVariant,
            ),
          ),
      ],
    );

    Widget selectedOption(DesignChoiceOption<T> option, Widget child) =>
        Semantics(selected: option.value == choice.value, child: child);

    if (touch) {
      return choice.trigger(() async {
        final picked = await showDialog<T>(
          context: context,
          builder: (context) => DesignDialog.selection(
            title: choice.title,
            body: SingleChildScrollView(
              padding: const EdgeInsets.fromLTRB(16, 0, 16, 16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  for (final option in choice.options) ...[
                    selectedOption(
                      option,
                      TextButton(
                        style: TextButton.styleFrom(
                          minimumSize: const Size(0, DesignMetrics.touchTarget),
                          alignment: AlignmentDirectional.centerStart,
                          backgroundColor: option.value == choice.value
                              ? scheme.primaryContainer
                              : scheme.surfaceContainerHighest,
                          foregroundColor: option.value == choice.value
                              ? scheme.primary
                              : scheme.onSurface,
                        ),
                        onPressed: option.enabled
                            ? () => Navigator.pop(context, option.value)
                            : null,
                        child: Row(
                          children: [
                            Expanded(child: optionLabel(option)),
                            if (option.value == choice.value) ...[
                              const SizedBox(width: 8),
                              const Icon(Icons.check, size: 16),
                            ],
                          ],
                        ),
                      ),
                    ),
                    if (option != choice.options.last)
                      const SizedBox(height: 4),
                  ],
                ],
              ),
            ),
          ),
        );
        if (!mounted || picked == null) return;
        if (widget.options.any(
          (option) => option.value == picked && option.enabled,
        )) {
          widget.onChanged?.call(picked);
        }
      });
    }

    return LayoutBuilder(
      builder: (context, constraints) {
        final view = View.of(context);
        final width = math.min(
          choice.menuWidth ?? math.min(constraints.maxWidth, 420.0),
          math.max(1.0, view.physicalSize.width / view.devicePixelRatio - 16),
        );
        return MenuAnchor(
          animated: DesignMotion.enabled(context),
          crossAxisUnconstrained: false,
          alignmentOffset: Offset(
            choice.alignToEnd ? -width - DesignMetrics.formInset : 0,
            choice.alignToEnd ? 4 - DesignMetrics.formRowVerticalPadding : 4,
          ),
          style: MenuStyle(
            alignment: choice.alignToEnd
                ? AlignmentDirectional.bottomEnd
                : null,
            visualDensity: VisualDensity.standard,
            padding: const WidgetStatePropertyAll(EdgeInsets.all(4)),
            minimumSize: WidgetStatePropertyAll(Size(width, 0)),
            maximumSize: WidgetStatePropertyAll(Size(width, double.infinity)),
            backgroundColor: WidgetStatePropertyAll(scheme.surface),
            surfaceTintColor: const WidgetStatePropertyAll(Colors.transparent),
            elevation: const WidgetStatePropertyAll(4),
            side: WidgetStatePropertyAll(BorderSide(color: scheme.outline)),
            shape: WidgetStatePropertyAll(
              RoundedRectangleBorder(
                borderRadius: BorderRadius.circular(DesignMetrics.groupRadius),
              ),
            ),
          ),
          menuChildren: [
            for (final option in choice.options)
              selectedOption(
                option,
                MenuItemButton(
                  autofocus: option.enabled && option.value == choice.value,
                  style: TextButton.styleFrom(
                    minimumSize: const Size(0, DesignMetrics.buttonMinHeight),
                    tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                    padding: const EdgeInsets.symmetric(
                      horizontal: 9,
                      vertical: 7,
                    ),
                    alignment: AlignmentDirectional.centerStart,
                    backgroundColor: option.value == choice.value
                        ? scheme.primaryContainer
                        : null,
                    foregroundColor: option.value == choice.value
                        ? scheme.primary
                        : scheme.onSurface,
                    shape: RoundedRectangleBorder(
                      borderRadius: BorderRadius.circular(8),
                    ),
                  ),
                  onPressed: option.enabled
                      ? () => onChanged(option.value)
                      : null,
                  child: optionLabel(option),
                ),
              ),
          ],
          builder: (context, menu, _) => choice.trigger(() {
            if (menu.isOpen) {
              menu.close();
            } else {
              menu.open();
            }
          }),
        );
      },
    );
  }
}

class DesignChoiceRow<T> extends StatelessWidget {
  const DesignChoiceRow({
    super.key,
    required this.title,
    required this.value,
    required this.options,
    required this.onChanged,
    this.hint,
  });

  final String title;
  final T value;
  final List<DesignChoiceOption<T>> options;
  final ValueChanged<T>? onChanged;
  final String? hint;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final label =
        hint ??
        options.where((option) => option.value == value).firstOrNull?.label ??
        '暂无数据';
    return LayoutBuilder(
      builder: (context, constraints) {
        final controlWidth = DesignFormRow.controlWidth(
          context,
          constraints.maxWidth,
        );
        return DesignChoice<T>(
          title: '选择$title',
          value: value,
          options: options,
          onChanged: onChanged,
          menuWidth: controlWidth,
          alignToEnd: true,
          trigger: (onOpen) => DesignFormRow(
            title: title,
            onTap: onOpen,
            control: DesignChoiceOutline(
              enabled: onOpen != null,
              child: ConstrainedBox(
                constraints: const BoxConstraints(
                  minHeight: DesignMetrics.formControlMinHeight,
                ),
                child: Padding(
                  padding: const EdgeInsetsDirectional.fromSTEB(
                    DesignMetrics.textFieldInset,
                    6,
                    DesignMetrics.textFieldInset,
                    6,
                  ),
                  child: DesignChoiceValue(
                    label: Text(
                      label,
                      style: DesignFormRow.valueStyle.copyWith(
                        color: onOpen == null
                            ? theme.colorScheme.onSurfaceVariant
                            : theme.colorScheme.onSurface,
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
        );
      },
    );
  }
}

class DesignChoiceOutline extends StatelessWidget {
  const DesignChoiceOutline({
    super.key,
    required this.enabled,
    required this.child,
  });

  final bool enabled;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    final radius = BorderRadius.circular(DesignMetrics.formRadius);
    return DecoratedBox(
      position: DecorationPosition.foreground,
      decoration: BoxDecoration(
        border: Border.all(color: colors.outline),
        borderRadius: radius,
      ),
      child: Ink(
        decoration: BoxDecoration(
          color: enabled
              ? colors.surfaceContainerLow
              : colors.surfaceContainerHighest,
          borderRadius: radius,
        ),
        child: child,
      ),
    );
  }
}

class DesignChoiceValue extends StatelessWidget {
  const DesignChoiceValue({super.key, required this.label, this.arrowKey});

  final Widget label;
  final Key? arrowKey;
  static const arrowWidth = 10.0;

  @override
  Widget build(BuildContext context) => Row(
    children: [
      Expanded(child: label),
      // The glyph's side bearings sit outside the visible arrow slot.
      SizedBox(
        key: arrowKey,
        width: arrowWidth,
        height: 20,
        child: const OverflowBox(
          minWidth: 20,
          maxWidth: 20,
          child: Icon(Icons.unfold_more, size: 20),
        ),
      ),
    ],
  );
}

class DesignSwatchLabel extends StatelessWidget {
  const DesignSwatchLabel({
    super.key,
    required this.color,
    required this.child,
  });
  final Color? color;
  final Widget child;
  @override
  Widget build(BuildContext context) => color == null
      ? child
      : Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            DecoratedBox(
              decoration: BoxDecoration(shape: BoxShape.circle, color: color),
              child: const SizedBox.square(dimension: 12),
            ),
            const SizedBox(width: 8),
            Flexible(child: child),
          ],
        );
}
