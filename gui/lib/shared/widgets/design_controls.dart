import 'package:sidravia_gui/shared/theme/design_motion.dart';
import 'package:sidravia_gui/shared/widgets/design_ink.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';

import 'design_form_row.dart';
import 'design_groups.dart' show shortUiText;

class DesignSwitch extends StatelessWidget {
  const DesignSwitch({
    super.key,
    required this.value,
    required this.onChanged,
    required this.label,
  });
  final bool value;
  final ValueChanged<bool>? onChanged;
  final String label;
  @override
  Widget build(BuildContext context) {
    final platform = Theme.of(context).platform;
    final touch = DesignMetrics.isTouchPlatform(platform);
    final scheme = Theme.of(context).colorScheme;
    return Semantics(
      label: label,
      toggled: value,
      enabled: onChanged != null,
      child: DesignInk(
        feedbackColor: value ? scheme.onPrimary : null,
        onTap: onChanged == null ? null : () => onChanged!(!value),
        borderRadius: BorderRadius.circular(22),
        child: SizedBox(
          width: touch ? DesignMetrics.touchTarget : DesignMetrics.switchWidth,
          height: touch ? 48 : 22,
          child: Center(
            child: Opacity(
              opacity: onChanged == null ? .6 : 1,
              child: AnimatedContainer(
                duration: DesignMotion.duration(context),
                curve: Curves.easeOut,
                width: DesignMetrics.switchWidth,
                height: 22,
                decoration: BoxDecoration(
                  color: value
                      ? scheme.primary
                      : scheme.surfaceContainerHighest,
                  border: value ? null : Border.all(color: scheme.outline),
                  borderRadius: BorderRadius.circular(22),
                ),
                child: AnimatedAlign(
                  duration: DesignMotion.duration(context),
                  curve: Curves.easeOut,
                  alignment: value
                      ? Alignment.centerRight
                      : Alignment.centerLeft,
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 3),
                    child: Container(
                      width: 16,
                      height: 16,
                      decoration: BoxDecoration(
                        color: value
                            ? scheme.onPrimary
                            : scheme.surfaceContainerLow,
                        border: value
                            ? null
                            : Border.all(color: scheme.outline),
                        shape: BoxShape.circle,
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class DesignInputRow extends StatelessWidget {
  const DesignInputRow({
    super.key,
    required this.label,
    required this.controller,
    required this.enabled,
    this.obscureText = false,
    this.largeHint = false,
    this.hint,
    this.error,
    this.helper,
    this.trailing,
    this.trailingWidth,
  });
  final String label;
  final TextEditingController controller;
  final bool enabled, obscureText, largeHint;
  final String? hint, error, helper;
  final Widget? trailing;
  final double? trailingWidth;

  bool _rejectMultiline(BuildContext context, String text) {
    if (!text.contains('\n') && !text.contains('\r')) return false;
    ScaffoldMessenger.of(context)
        .showSnackBar(const SnackBar(content: Text('输入中包含换行，已拒绝本次输入。原内容未更改。')));
    return true;
  }

  Future<void> _pasteCredential(BuildContext context) async {
    ClipboardData? clipboard;
    try {
      clipboard = await Clipboard.getData(Clipboard.kTextPlain);
    } on PlatformException {
      if (context.mounted) {
        ScaffoldMessenger.of(context)
            .showSnackBar(const SnackBar(content: Text('无法读取剪贴板，原内容未更改。')));
      }
      return;
    }
    if (!context.mounted || !enabled || clipboard?.text == null) return;
    final pasted = clipboard!.text!;
    // Flutter's single-line formatter would silently join lines. Reject the
    // whole paste before it reaches that formatter, for keyboard and toolbar.
    if (_rejectMultiline(context, pasted)) return;
    final value = controller.value;
    final selection = value.selection;
    final start = selection.isValid ? selection.start : value.text.length;
    final end = selection.isValid ? selection.end : value.text.length;
    controller.value = TextEditingValue(
      text: value.text.replaceRange(start, end, pasted),
      selection: TextSelection.collapsed(offset: start + pasted.length),
    );
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    const fieldHeight = DesignMetrics.formControlMinHeight;
    final touch = DesignMetrics.isTouchPlatform(Theme.of(context).platform);
    final hintStyle = largeHint
        ? DesignFormRow.valueStyle.copyWith(fontSize: touch ? 16 : 14)
        : DesignFormRow.valueStyle;
    final restingBorder = OutlineInputBorder(
      borderRadius: BorderRadius.circular(DesignMetrics.formRadius),
      borderSide: BorderSide(
        color: error == null ? scheme.outline : scheme.error,
      ),
      gapPadding: 0,
    );
    final field = Semantics(
      onPaste: enabled ? () => _pasteCredential(context) : null,
      onSetText: enabled
          ? (text) {
              if (_rejectMultiline(context, text)) return;
              controller.value = TextEditingValue(
                text: text,
                selection: TextSelection.collapsed(offset: text.length),
              );
            }
          : null,
      child: Actions(
        actions: {
          PasteTextIntent: CallbackAction<PasteTextIntent>(
            onInvoke: (_) {
              _pasteCredential(context);
              return null;
            },
          ),
        },
        child: TextField(
          controller: controller,
          enabled: enabled,
          obscureText: obscureText,
          autocorrect: false,
          enableSuggestions: false,
          smartDashesType: SmartDashesType.disabled,
          smartQuotesType: SmartQuotesType.disabled,
          contextMenuBuilder: (context, state) =>
              AdaptiveTextSelectionToolbar.buttonItems(
                anchors: state.contextMenuAnchors,
                buttonItems: [
                  for (final item in state.contextMenuButtonItems)
                    if (item.type == ContextMenuButtonType.paste)
                      ContextMenuButtonItem(
                        type: ContextMenuButtonType.paste,
                        onPressed: () {
                          ContextMenuController.removeAny();
                          _pasteCredential(context);
                        },
                      )
                    else
                      item,
                ],
              ),
          textAlign: TextAlign.start,
          style: DesignFormRow.valueStyle,
          strutStyle: StrutStyle.fromTextStyle(DesignFormRow.valueStyle),
          textAlignVertical: TextAlignVertical.center,
          decoration: InputDecoration(
            hintText: hint,
            hintStyle: hintStyle.copyWith(color: scheme.onSurfaceVariant),
            visualDensity: VisualDensity.standard,
            filled: true,
            fillColor: enabled
                ? scheme.surfaceContainerLow
                : scheme.surfaceContainerHighest,
            border: restingBorder,
            enabledBorder: restingBorder,
            focusedBorder: restingBorder.copyWith(
              borderSide: BorderSide(
                color: error == null ? scheme.primary : scheme.error,
                width: 2,
              ),
            ),
            disabledBorder: restingBorder,
            contentPadding: EdgeInsetsDirectional.fromSTEB(
              DesignMetrics.textFieldInset,
              8,
              trailing == null
                  ? DesignMetrics.textFieldInset
                  : trailingWidth ?? fieldHeight,
              8,
            ),
            constraints: BoxConstraints(minHeight: fieldHeight),
          ),
        ),
      ),
    );
    final textField = MergeSemantics(child: field);
    final input = Stack(
      alignment: AlignmentDirectional.centerEnd,
      children: [
        textField,
        if (trailing != null)
          SizedBox(
            width: trailingWidth ?? fieldHeight,
            height: fieldHeight,
            child: trailing,
          ),
      ],
    );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        DesignFormRow(
          title: label,
          helper: error == null ? helper : null,
          control: input,
        ),
        if (error != null)
          Padding(
            padding: const EdgeInsets.fromLTRB(
              DesignMetrics.formInset,
              0,
              DesignMetrics.formInset,
              8,
            ),
            child: Text(
              shortUiText(error!),
              style: DesignFormRow.valueStyle.copyWith(color: scheme.error),
            ),
          ),
      ],
    );
  }
}
