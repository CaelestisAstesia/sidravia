import 'package:sidravia_gui/shared/widgets/design_ink.dart';
import 'package:flutter/material.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';
import 'package:sidravia_gui/shared/widgets/design_groups.dart'
    show shortUiText;

/// Shared alignment for editable fields, selectors, and read-only form values.
class DesignFormRow extends StatelessWidget {
  const DesignFormRow({
    super.key,
    required this.title,
    required this.control,
    this.helper,
    this.onTap,
  });

  final String title;
  final Widget control;
  final String? helper;
  final VoidCallback? onTap;

  static const _gap = 16.0;
  static const valueStyle = TextStyle(
    fontSize: DesignMetrics.valueFont,
    fontWeight: FontWeight.w400,
    height: 1.5,
    leadingDistribution: TextLeadingDistribution.even,
  );

  static double _contentWidth(double rowWidth) =>
      rowWidth - 2 * DesignMetrics.formInset;

  static double controlWidth(BuildContext context, double rowWidth) {
    final available = _contentWidth(rowWidth);
    final inlineWidth = 190 + MediaQuery.textScalerOf(context).scale(52);
    return available < inlineWidth ? available : (available - _gap) * .70;
  }

  @override
  Widget build(BuildContext context) {
    final label = Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          title,
          style: const TextStyle(
            fontSize: DesignMetrics.bodyFont,
            fontWeight: FontWeight.w500,
            height: 20 / 13,
            leadingDistribution: TextLeadingDistribution.even,
          ),
        ),
        if (helper case final helper?) ...[
          const SizedBox(height: DesignMetrics.subtitleGap),
          Text(
            shortUiText(helper),
            style: TextStyle(
              fontSize: DesignMetrics.captionFont,
              height: 1.35,
              color: Theme.of(context).colorScheme.onSurfaceVariant,
            ),
          ),
        ],
      ],
    );
    final content = LayoutBuilder(
      builder: (context, constraints) {
        final width = controlWidth(context, constraints.maxWidth);
        final field = SizedBox(width: width, child: control);
        return Padding(
          padding: const EdgeInsets.symmetric(
            horizontal: DesignMetrics.formInset,
            vertical: DesignMetrics.formRowVerticalPadding,
          ),
          child: width == _contentWidth(constraints.maxWidth)
              ? Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [label, const SizedBox(height: 8), field],
                )
              : Row(
                  children: [
                    Expanded(child: label),
                    const SizedBox(width: _gap),
                    field,
                  ],
                ),
        );
      },
    );
    if (onTap == null) return content;
    return Semantics(
      button: true,
      child: Material(
        type: MaterialType.transparency,
        child: DesignInk(onTap: onTap, child: content),
      ),
    );
  }
}
