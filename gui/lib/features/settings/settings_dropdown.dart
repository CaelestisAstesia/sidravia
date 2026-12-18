import 'package:sidravia_gui/shared/widgets/design_choice.dart';
import 'package:flutter/material.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';

// Size every trigger for the longest settings option, even when its row is hidden.
const notificationClickLabel = '发送通知，点击查看';

class SettingsColumnWidth extends InheritedWidget {
  const SettingsColumnWidth({
    super.key,
    required this.width,
    required super.child,
  });
  final double width;
  static double of(BuildContext context) =>
      context
          .dependOnInheritedWidgetOfExactType<SettingsColumnWidth>()
          ?.width ??
      DesignMetrics.choiceWidth(MediaQuery.sizeOf(context).width);
  @override
  bool updateShouldNotify(SettingsColumnWidth oldWidget) =>
      width != oldWidget.width;
}

class SettingsDropdown<T> extends StatelessWidget {
  const SettingsDropdown({
    super.key,
    required this.frameKey,
    required this.value,
    required this.labels,
    required this.onChanged,
    this.dropdownKey,
    this.regionKey,
    this.swatch,
    this.hint,
    this.title = '选择',
    this.disabledValues = const {},
  });
  final Key frameKey;
  final Key? dropdownKey;
  final T? value;
  final Map<T, String> labels;
  final ValueChanged<T>? onChanged;
  final Key Function(T)? regionKey;
  final Color Function(T)? swatch;
  final String? hint;
  final String title;
  final Set<T> disabledValues;
  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final style = Theme.of(context).textTheme.bodyMedium!.copyWith(
      fontSize: DesignMetrics.valueFont,
      height: 1.5,
      leadingDistribution: TextLeadingDistribution.even,
      color: onChanged == null ? scheme.onSurfaceVariant : scheme.onSurface,
    );
    final selectedLabel = labels[value] ?? hint ?? '';
    final width = SettingsColumnWidth.of(context);
    // Equal edge padding for the leading label and trailing arrow. Measure
    // long labels after reserving only the actual trailing arrow slot.
    const horizontalPadding = 12.0;
    final textWidth =
        width - 2 * horizontalPadding - DesignChoiceValue.arrowWidth;
    final painter = TextPainter(
      text: TextSpan(text: notificationClickLabel, style: style),
      textDirection: Directionality.of(context),
      textScaler: MediaQuery.textScalerOf(context),
    )..layout(maxWidth: textWidth);
    final height = (painter.height + DesignMetrics.rowPadding)
        .clamp(DesignMetrics.formControlMinHeight, double.infinity)
        .toDouble();
    painter.dispose();
    const shape = RoundedRectangleBorder(
      borderRadius: BorderRadius.all(Radius.circular(DesignMetrics.formRadius)),
    );
    final buttonStyle = TextButton.styleFrom(
      fixedSize: Size(width, height),
      minimumSize: Size.zero,
      maximumSize: Size(width, height),
      padding: const EdgeInsets.symmetric(horizontal: horizontalPadding),
      tapTargetSize: MaterialTapTargetSize.shrinkWrap,
      visualDensity: VisualDensity.standard,
      alignment: AlignmentDirectional.centerStart,
      textStyle: style,
      foregroundColor: scheme.onSurface,
      shape: shape,
    );
    return SizedBox(
      key: frameKey,
      width: width,
      height: height,
      child: DesignChoice<T>(
        title: title,
        value: value,
        menuWidth: width,
        options: [
          for (final entry in labels.entries)
            DesignChoiceOption(
              entry.key,
              entry.value,
              swatch: swatch?.call(entry.key),
              enabled: !disabledValues.contains(entry.key),
            ),
        ],
        onChanged: onChanged,
        trigger: (onOpen) => DesignChoiceOutline(
          enabled: onOpen != null,
          child: TextButton(
            key: dropdownKey,
            style: buttonStyle,
            onPressed: onOpen,
            child: DesignChoiceValue(
              arrowKey: const ValueKey('settings-dropdown-arrow'),
              label: DesignSwatchLabel(
                color: value == null ? null : swatch?.call(value as T),
                child: Text(
                  selectedLabel,
                  semanticsLabel: '$title，$selectedLabel',
                  key: value == null ? null : regionKey?.call(value as T),
                  style: style,
                  textAlign: TextAlign.start,
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
