import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/connection/state/gui_capabilities.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';
import 'package:sidravia_gui/shared/widgets/design_icon_button.dart';
import 'package:sidravia_gui/shared/widgets/feedback_pill.dart';
import 'package:sidravia_gui/shared/widgets/insecure_storage_confirmation.dart';

import 'configuration_removal.dart';
import 'connection_configuration_dialog.dart';

class ConfigurationCatalogPage extends StatefulWidget {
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
  State<ConfigurationCatalogPage> createState() =>
      _ConfigurationCatalogPageState();
}

class _ConfigurationCatalogPageState extends State<ConfigurationCatalogPage> {
  String? _revealedId;
  final _deleteFocus = FocusNode();
  double _horizontalDrag = 0;

  @override
  void dispose() {
    _deleteFocus.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final controller = widget.controller;
    final caps = controller.capabilities;
    final configurations = caps.catalogReady
        ? caps.snapshot!.configurations
        : const <ConfigurationSummary>[];
    return DesignPage(
      children: [
        DesignHeader(
          title: '连接配置',
          onBack: widget.onBack,
          actions: [
            DesignIconButton(
              tooltip: '添加配置',
              icon: Icons.add,
              onPressed: caps.canCreate ? widget.onAdd : null,
            ),
          ],
        ),
        if (configurations.isEmpty)
          DesignHelper(
            caps.catalogReady
                ? '尚无连接配置'
                : switch (caps.capability) {
                    GuiCapabilityState.unsupported => '当前平台暂不支持连接配置',
                    GuiCapabilityState.daemonUnavailable =>
                      '核心服务未运行，暂时无法读取连接配置',
                    _ => '通信尚未就绪，暂时无法读取连接配置',
                  },
          )
        else
          DesignGroup(
            children: [
              for (final item in configurations)
                _row(item, caps.editableTarget(item.id)),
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

  Widget _row(ConfigurationSummary item, ConfigurationSummary? editable) {
    final label = configurationLabel(item);
    final controller = widget.controller;
    final selected =
        controller.capabilities.selectedConfiguration?.id == item.id;
    final revealed = _revealedId == item.id;
    final canEdit = editable != null && !widget.controller.busy;
    final canDelete = canEdit && item.version?.isNotEmpty == true;
    final canSelect =
        controller.capabilities.canSetOrdinaryAutomation &&
        editable?.version?.isNotEmpty == true;
    void reveal({bool focus = false}) {
      setState(() => _revealedId = item.id);
      if (focus) {
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (mounted && _revealedId == item.id) _deleteFocus.requestFocus();
        });
      }
    }

    final scheme = Theme.of(context).colorScheme;
    return CallbackShortcuts(
      key: ValueKey('configuration-${item.id}'),
      bindings: {
        if (canDelete) ...{
          const SingleActivator(LogicalKeyboardKey.delete): () =>
              reveal(focus: true),
          const SingleActivator(LogicalKeyboardKey.f10, shift: true): () =>
              reveal(focus: true),
        },
      },
      child: GestureDetector(
        onSecondaryTap: canDelete ? reveal : null,
        onHorizontalDragStart: canDelete ? (_) => _horizontalDrag = 0 : null,
        onHorizontalDragUpdate: canDelete
            ? (event) => _horizontalDrag += event.primaryDelta!
            : null,
        onHorizontalDragEnd: canDelete
            ? (_) {
                if (_horizontalDrag <= -35) reveal();
                if (_horizontalDrag >= 35 && revealed) {
                  setState(() => _revealedId = null);
                }
              }
            : null,
        child: ColoredBox(
          color: selected ? scheme.secondaryContainer : Colors.transparent,
          child: Row(
            children: [
              Expanded(
                child: Semantics(
                  selected: selected,
                  child: DesignRow(
                    title: label,
                    subtitle: configurationIdentity(item),
                    leading: Icon(
                      selected
                          ? Icons.radio_button_checked
                          : Icons.radio_button_unchecked,
                      color: selected
                          ? scheme.primary
                          : scheme.onSurfaceVariant,
                    ),
                    trailing: const SizedBox.shrink(),
                    onTap: !canSelect
                        ? null
                        : () {
                            setState(() => _revealedId = null);
                            controller.setOrdinaryAutomation(
                              target: item,
                              onInsecureStorageConfirmation: (operation) =>
                                  context.mounted
                                  ? confirmInsecureStorage(context, operation)
                                  : Future.value(false),
                            );
                          },
                  ),
                ),
              ),
              IconButton(
                tooltip: '编辑 $label',
                icon: const Icon(Icons.edit_outlined),
                onPressed: canEdit ? () => widget.onEdit(item.id) : null,
              ),
              if (revealed && canDelete)
                IconButton(
                  focusNode: _deleteFocus,
                  tooltip: '删除 $label',
                  color: scheme.error,
                  icon: const Icon(Icons.delete_outline),
                  onPressed: () async {
                    final deleted = await confirmConfigurationRemoval(
                      context,
                      widget.controller,
                      item,
                    );
                    if (mounted && deleted) {
                      setState(() => _revealedId = null);
                    }
                  },
                ),
              const SizedBox(width: 4),
            ],
          ),
        ),
      ),
    );
  }
}
