import 'package:flutter/material.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';
import 'package:sidravia_gui/shared/widgets/design_form_row.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

/// Owns only editing/reveal presentation; the page owns the password draft.
class ConfigurationPasswordRow extends StatefulWidget {
  const ConfigurationPasswordRow({
    super.key,
    required this.controller,
    required this.credentialStored,
    required this.enabled,
    required this.onCancel,
    this.error,
    this.savedStorage,
    this.storage = ConfigurationPasswordStorage.keyring,
    this.onStorageChanged,
  });

  final TextEditingController controller;
  final bool credentialStored, enabled;
  final String? error;
  final VoidCallback onCancel;
  final ConfigurationPasswordStorage? savedStorage;
  final ConfigurationPasswordStorage storage;
  final ValueChanged<ConfigurationPasswordStorage>? onStorageChanged;

  @override
  State<ConfigurationPasswordRow> createState() =>
      _ConfigurationPasswordRowState();
}

class _ConfigurationPasswordRowState extends State<ConfigurationPasswordRow> {
  bool _editing = false, _revealed = false;

  @override
  void didUpdateWidget(covariant ConfigurationPasswordRow oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (!widget.enabled) _revealed = false;
  }

  void _toggleReveal() => setState(() => _revealed = !_revealed);

  void _cancel() {
    widget.controller.clear();
    setState(() {
      _editing = false;
      _revealed = false;
    });
    widget.onCancel();
  }

  Widget _storageRow(Widget? cancel) {
    const title = '密码保存方式';
    final keyring = widget.storage == ConfigurationPasswordStorage.keyring;
    final subtitle = keyring ? '系统密钥环' : '本地明文存储';
    final toggle = DesignSwitch(
      key: const ValueKey('password-storage-switch'),
      label: '使用系统密钥环',
      value: keyring,
      onChanged: widget.enabled
          ? (useKeyring) => widget.onStorageChanged!(
              useKeyring
                  ? ConfigurationPasswordStorage.keyring
                  : ConfigurationPasswordStorage.plaintext,
            )
          : null,
    );
    final scheme = Theme.of(context).colorScheme;
    final labelStyle = TextStyle(
      fontSize: DesignMetrics.valueFont,
      fontWeight: FontWeight.w500,
      color: scheme.onSurfaceVariant,
    );
    final label = Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(title, style: labelStyle),
        const SizedBox(height: DesignMetrics.subtitleGap),
        Text(
          subtitle,
          style: TextStyle(
            fontSize: DesignMetrics.captionFont,
            color: scheme.onSurfaceVariant,
          ),
        ),
      ],
    );
    const spacing = 8.0;
    final actions = Wrap(
      alignment: WrapAlignment.end,
      crossAxisAlignment: WrapCrossAlignment.center,
      spacing: spacing,
      runSpacing: spacing,
      children: [
        Semantics(container: true, child: toggle),
        if (cancel != null) Semantics(container: true, child: cancel),
      ],
    );

    return LayoutBuilder(
      builder: (context, constraints) {
        double measure(String text, TextStyle style) {
          final painter = TextPainter(
            text: TextSpan(
              text: text,
              style: DefaultTextStyle.of(context).style.merge(style),
            ),
            textDirection: Directionality.of(context),
            textScaler: MediaQuery.textScalerOf(context),
          )..layout();
          final width = painter.width.ceilToDouble();
          painter.dispose();
          return width;
        }

        final touch = DesignMetrics.isTouchPlatform(Theme.of(context).platform);
        final labelWidth = measure(title, labelStyle);
        final cancelWidth = cancel == null
            ? 0.0
            : measure('取消更改', AppButtonStyles.inlineActionText) +
                  2 * AppButtonStyles.inlineActionHorizontalPadding +
                  spacing;
        final switchWidth = touch
            ? DesignMetrics.touchTarget
            : DesignMetrics.switchWidth;
        final inlineWidth = labelWidth + cancelWidth + switchWidth + spacing;
        if (constraints.maxWidth >= inlineWidth) {
          return Row(
            children: [
              Expanded(child: label),
              const SizedBox(width: spacing),
              actions,
            ],
          );
        }
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            label,
            const SizedBox(height: spacing),
            actions,
          ],
        );
      },
    );
  }

  @override
  Widget build(BuildContext context) {
    if (widget.credentialStored &&
        !_editing &&
        widget.controller.text.isEmpty) {
      final colors = Theme.of(context).colorScheme;
      return DesignFormRow(
        title: '密码',
        control: DecoratedBox(
          decoration: BoxDecoration(
            color: colors.surfaceContainerLow,
            border: Border.all(color: colors.outline),
            borderRadius: BorderRadius.circular(DesignMetrics.formRadius),
          ),
          child: ConstrainedBox(
            constraints: const BoxConstraints(
              minHeight: DesignMetrics.formControlMinHeight,
            ),
            child: Padding(
              padding: const EdgeInsetsDirectional.only(
                start: DesignMetrics.textFieldInset,
                end:
                    DesignMetrics.textFieldInset -
                    AppButtonStyles.inlineActionHorizontalPadding,
              ),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      switch (widget.savedStorage) {
                        ConfigurationPasswordStorage.keyring => '已保存密码（系统密钥环）',
                        ConfigurationPasswordStorage.plaintext => '已保存密码（明文）',
                        null => '已保存密码',
                      },
                      style: DesignFormRow.valueStyle.copyWith(
                        color: colors.onSurfaceVariant,
                      ),
                    ),
                  ),
                  TextButton(
                    style: AppButtonStyles.inlineAction(context),
                    onPressed: widget.enabled
                        ? () => setState(() => _editing = true)
                        : null,
                    child: const Text('更改'),
                  ),
                ],
              ),
            ),
          ),
        ),
      );
    }
    final cancel = widget.credentialStored
        ? TextButton(
            style: AppButtonStyles.inlineAction(context),
            onPressed: widget.enabled ? _cancel : null,
            child: const Text('取消更改'),
          )
        : null;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        DesignInputRow(
          label: '密码',
          controller: widget.controller,
          enabled: widget.enabled,
          obscureText: !_revealed,
          largeHint: true,
          hint: widget.credentialStored ? '输入新密码' : '输入密码',
          error: widget.error,
          helper: widget.credentialStored ? null : '首次连接请填写账号和密码',
          trailingWidth:
              MediaQuery.textScalerOf(context)
                  .scale(2 * DesignMetrics.valueFont) +
              AppButtonStyles.inlineActionHorizontalPadding +
              DesignMetrics.textFieldInset,
          trailing: Padding(
            padding: const EdgeInsetsDirectional.only(
              end:
                  DesignMetrics.textFieldInset -
                  AppButtonStyles.inlineActionHorizontalPadding,
            ),
            child: Semantics(
              container: true,
              child: Tooltip(
                message: _revealed ? '隐藏密码' : '显示密码',
                child: TextButton(
                  style: AppButtonStyles.inlineAction(context),
                  onPressed: widget.enabled ? _toggleReveal : null,
                  child: Text(_revealed ? '隐藏' : '显示'),
                ),
              ),
            ),
          ),
        ),
        if (widget.onStorageChanged != null)
          Padding(
            key: const ValueKey('password-storage-options'),
            padding: const EdgeInsetsDirectional.fromSTEB(
              DesignMetrics.formInset,
              0,
              DesignMetrics.formInset,
              8,
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Divider(
                  height: 0,
                  thickness: 0,
                  color: Theme.of(context).colorScheme.outlineVariant,
                ),
                const SizedBox(height: 8),
                _storageRow(cancel),
              ],
            ),
          )
        else if (cancel != null)
          Align(
            alignment: AlignmentDirectional.centerEnd,
            child: Padding(
              padding: const EdgeInsets.only(
                right: DesignMetrics.formInset,
                bottom: 4,
              ),
              child: cancel,
            ),
          ),
      ],
    );
  }
}
