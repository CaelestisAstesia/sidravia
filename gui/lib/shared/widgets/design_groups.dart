import 'package:sidravia_gui/shared/widgets/design_ink.dart';
import 'package:sidravia_gui/shared/theme/design_effects.dart';
import 'package:flutter/material.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';

import 'delayed_activity.dart';

/// Short display hints omit terminal full stops; paragraphs and values keep
/// their original punctuation at their own presentation boundary.
String shortUiText(String text) =>
    text.trimRight().replaceFirst(RegExp(r'[。.]+$'), '');

class DesignSectionTitle extends StatelessWidget {
  const DesignSectionTitle(this.title, {super.key});
  final String title;
  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.only(bottom: 10),
    child: Text(
      title,
      style: TextStyle(
        fontSize: DesignMetrics.captionFont,
        height: 16 / 11,
        letterSpacing: .66,
        fontWeight: FontWeight.w700,
        color: Theme.of(context).colorScheme.onSurfaceVariant,
      ),
    ),
  );
}

class DesignGroup extends StatelessWidget {
  const DesignGroup({super.key, required this.children})
    : _verticalInset = DesignMetrics.formInset - DesignMetrics.rowPadding;
  const DesignGroup.form({super.key, required this.children})
    : _verticalInset = DesignMetrics.formRowVerticalPadding;

  final List<Widget> children;
  final double _verticalInset;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final colors = theme.colorScheme;
    final decoration = DesignEffects.groupDecoration(colors);
    return DecoratedBox(
      decoration: decoration,
      child: Theme(
        data: theme.copyWith(
          colorScheme: colors.copyWith(
            surfaceContainerLow: Color.alphaBlend(
              colors.onSurface.withValues(
                alpha: colors.brightness == Brightness.dark ? .055 : .035,
              ),
              colors.surface,
            ),
            outline: colors.outlineVariant,
          ),
        ),
        child: Material(
          type: MaterialType.transparency,
          borderRadius: DesignEffects.groupCorners,
          clipBehavior: Clip.antiAlias,
          child: Padding(
            padding: EdgeInsets.symmetric(vertical: _verticalInset),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                for (var i = 0; i < children.length; i++) ...[
                  if (i > 0) const DesignDivider(),
                  children[i],
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class DesignDivider extends StatelessWidget {
  const DesignDivider({super.key});

  @override
  Widget build(BuildContext context) => Divider(
    height: 0,
    thickness: 0,
    indent: DesignMetrics.formInset,
    endIndent: DesignMetrics.formInset,
    color: Theme.of(context).colorScheme.outlineVariant,
  );
}

class DesignRow extends StatelessWidget {
  const DesignRow({
    super.key,
    required this.title,
    this.subtitle,
    this.subtitleBusy = false,
    this.value,
    this.leading,
    this.trailing,
    this.onTap,
    this.valueActionIcon = Icons.chevron_right,
    this.danger = false,
    this.diagnostic = false,
  });
  final String title;
  final String? subtitle, value;
  final Widget? leading, trailing;
  final VoidCallback? onTap;
  final IconData valueActionIcon;
  final bool danger, diagnostic, subtitleBusy;
  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final content = ConstrainedBox(
      constraints: BoxConstraints(minHeight: DesignMetrics.rowMinHeight),
      child: Padding(
        padding: const EdgeInsets.symmetric(
          horizontal: DesignMetrics.formInset,
          vertical: DesignMetrics.rowPadding,
        ),
        child: Row(
          children: [
            if (leading != null) ...[leading!, const SizedBox(width: 12)],
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    title,
                    style: TextStyle(
                      fontSize: diagnostic
                          ? DesignMetrics.valueFont
                          : DesignMetrics.bodyFont,
                      height: diagnostic ? 1.5 : 19 / 13,
                      fontWeight: diagnostic
                          ? FontWeight.w400
                          : FontWeight.w500,
                      color: danger ? scheme.error : scheme.onSurface,
                    ),
                  ),
                  if (subtitle != null) ...[
                    const SizedBox(height: DesignMetrics.subtitleGap),
                    DelayedActivity(
                      active: subtitleBusy,
                      beside: true,
                      size: 12,
                      child: Text(
                        shortUiText(subtitle!),
                        style: TextStyle(
                          fontSize: DesignMetrics.captionFont,
                          height: 1.35,
                          color: scheme.onSurfaceVariant,
                        ),
                      ),
                    ),
                  ],
                ],
              ),
            ),
            if (value != null || trailing != null || onTap != null) ...[
              const SizedBox(width: 16),
              if (value != null)
                Flexible(
                  fit: FlexFit.tight,
                  child: Text(
                    value!,
                    textAlign: TextAlign.right,
                    style: TextStyle(
                      fontSize: diagnostic
                          ? DesignMetrics.captionFont
                          : DesignMetrics.valueFont,
                      color: scheme.onSurfaceVariant,
                    ),
                  ),
                ),
              if (value != null && onTap != null)
                Icon(valueActionIcon, size: 18, color: scheme.onSurfaceVariant),
              if (value == null)
                trailing ??
                    Icon(
                      Icons.chevron_right,
                      size: 18,
                      color: scheme.onSurfaceVariant,
                    ),
            ],
          ],
        ),
      ),
    );
    return Semantics(
      button: onTap != null,
      child: Material(
        color: Colors.transparent,
        child: onTap == null
            ? content
            : DesignInk(
                onTap: onTap,
                hoverColor: scheme.surfaceContainerHighest,
                child: content,
              ),
      ),
    );
  }
}

class DesignHelper extends StatelessWidget {
  const DesignHelper(this.text, {super.key});
  final String text;
  @override
  Widget build(BuildContext context) => Text(
    shortUiText(text),
    style: TextStyle(
      fontSize: DesignMetrics.captionFont,
      height: 1.5,
      color: Theme.of(context).colorScheme.onSurfaceVariant,
    ),
  );
}
