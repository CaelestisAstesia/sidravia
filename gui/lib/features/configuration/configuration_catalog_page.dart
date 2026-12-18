import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/connection/state/gui_capabilities.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';
import 'package:sidravia_gui/shared/widgets/design_icon_button.dart';
import 'package:sidravia_gui/shared/widgets/feedback_pill.dart';
import 'package:sidravia_gui/shared/widgets/insecure_storage_confirmation.dart';

import 'configuration_removal.dart';
import 'connection_configuration_dialog.dart';

class ConfigurationCatalogPage extends StatelessWidget {
  const ConfigurationCatalogPage({
    super.key,
    required this.controller,
    required this.onBack,
    required this.onAdd,
    required this.onEdit,
  });

  final GuiController controller;
  final VoidCallback onBack, onAdd;
  final ValueChanged<String> onEdit;

  @override
  Widget build(BuildContext context) {
    final caps = controller.capabilities;
    final configurations = caps.catalogReady
        ? caps.snapshot!.configurations
        : const <ConfigurationSummary>[];
    return DesignPage(
      children: [
        DesignHeader(
          title: '连接配置',
          onBack: onBack,
          actions: [
            DesignIconButton(
              tooltip: '添加配置',
              icon: Icons.add,
              onPressed: caps.canCreate ? onAdd : null,
            ),
          ],
        ),
        if (configurations.isEmpty)
          DesignHelper(
            caps.catalogReady
                ? '还没有连接配置'
                : switch (caps.capability) {
                    GuiCapabilityState.unsupported => '当前平台暂不支持连接配置',
                    GuiCapabilityState.daemonUnavailable =>
                      '后台服务未运行，暂时无法读取连接配置',
                    _ => '暂时无法与后台通信，无法读取连接配置',
                  },
          )
        else
          DesignGroup(
            children: [
              for (final item in configurations)
                _ConfigurationCatalogRow(
                  key: ValueKey('configuration-${item.id}'),
                  item: item,
                  controller: controller,
                  onEdit: onEdit,
                ),
            ],
          ),
        if (controller.notice case final String message)
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: FeedbackPill(
              message: message,
              onDismiss: () => controller.dismissNotice(message),
            ),
          ),
      ],
    );
  }
}

class _ConfigurationCatalogRow extends StatefulWidget {
  const _ConfigurationCatalogRow({
    super.key,
    required this.item,
    required this.controller,
    required this.onEdit,
  });

  final ConfigurationSummary item;
  final GuiController controller;
  final ValueChanged<String> onEdit;

  @override
  State<_ConfigurationCatalogRow> createState() =>
      _ConfigurationCatalogRowState();
}

class _ConfigurationCatalogRowState extends State<_ConfigurationCatalogRow> {
  final _deleteFocus = FocusNode();

  @override
  void dispose() {
    _deleteFocus.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final item = widget.item;
    final label = configurationLabel(item);
    final controller = widget.controller;
    final caps = controller.capabilities;
    final editable = caps.editableTarget(item.id);
    final selected = caps.selectedConfiguration?.id == item.id;
    final canEdit = editable != null && !controller.busy;
    final canDelete = canEdit && item.version?.isNotEmpty == true;
    final canSelect =
        caps.canSetOrdinaryAutomation && editable?.version?.isNotEmpty == true;
    final scheme = Theme.of(context).colorScheme;
    final row = Semantics(
      selected: selected,
      child: DesignRow(
        title: label,
        subtitle: configurationIdentity(item),
        leading: Icon(
          selected ? Icons.radio_button_checked : Icons.radio_button_unchecked,
          color: selected ? scheme.primary : scheme.onSurfaceVariant,
        ),
        trailing: const SizedBox.shrink(),
        onTap: !canSelect
            ? null
            : () => controller.setOrdinaryAutomation(
                target: item,
                onInsecureStorageConfirmation: (operation) => context.mounted
                    ? confirmInsecureStorage(context, operation)
                    : Future.value(false),
              ),
      ),
    );
    final style = AppButtonStyles.inlineAction(context);
    final actions = Wrap(
      alignment: WrapAlignment.end,
      crossAxisAlignment: WrapCrossAlignment.center,
      spacing: 4,
      runSpacing: 4,
      children: [
        Tooltip(
          message: '编辑 $label',
          child: TextButton(
            style: style,
            onPressed: canEdit ? () => widget.onEdit(item.id) : null,
            child: const Text('编辑'),
          ),
        ),
        Tooltip(
          message: '删除 $label',
          child: TextButton(
            focusNode: _deleteFocus,
            style: style.copyWith(
              foregroundColor: WidgetStateProperty.resolveWith(
                (states) =>
                    states.contains(WidgetState.disabled) ? null : scheme.error,
              ),
            ),
            onPressed: canDelete
                ? () => confirmConfigurationRemoval(context, controller, item)
                : null,
            child: const Text('删除'),
          ),
        ),
      ],
    );
    return CallbackShortcuts(
      bindings: {
        if (canDelete) ...{
          const SingleActivator(LogicalKeyboardKey.delete):
              _deleteFocus.requestFocus,
          const SingleActivator(LogicalKeyboardKey.f10, shift: true):
              _deleteFocus.requestFocus,
        },
      },
      child: ColoredBox(
        color: selected ? scheme.secondaryContainer : Colors.transparent,
        child: LayoutBuilder(
          builder: (context, constraints) {
            // Keep enough room for the configuration identity as text scales.
            final inlineWidth =
                120 + MediaQuery.textScalerOf(context).scale(112);
            if (constraints.maxWidth < inlineWidth) {
              return Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  row,
                  Padding(
                    padding: const EdgeInsets.fromLTRB(12, 0, 12, 8),
                    child: actions,
                  ),
                ],
              );
            }
            return Row(
              children: [
                Expanded(child: row),
                Padding(
                  padding: const EdgeInsets.only(right: 8),
                  child: actions,
                ),
              ],
            );
          },
        ),
      ),
    );
  }
}
