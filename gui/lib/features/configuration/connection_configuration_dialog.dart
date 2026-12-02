import 'package:flutter/material.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/connection/state/gui_capabilities.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

String configurationLabel(ConfigurationSummary target) =>
    target.displayName.isEmpty ? target.username : target.displayName;

String configurationIdentity(ConfigurationSummary target) => [
  target.institutionDisplayName,
  if (target.displayName.isNotEmpty) target.username,
  target.id,
].join(' · ');

Future<void> chooseConfigurationToConnect(
  BuildContext context,
  GuiController controller,
) async {
  if (!controller.capabilities.canChooseConfiguration ||
      !controller.supportsOverrideEditing ||
      controller.sessionNeedsReset) {
    return;
  }
  final generation = controller.connectionGeneration;
  final configurations = controller.snapshot!.configurations;
  ConfigurationSummary? selection;
  final target = await showDialog<ConfigurationSummary>(
    context: context,
    builder: (context) => StatefulBuilder(
      builder: (context, select) => ListenableBuilder(
        listenable: controller,
        builder: (context, _) {
          final chosen = selection;
          bool canConnect(ConfigurationSummary item) => controller
              .canConnectSelectedConfiguration(item, generation: generation);
          final enabled = chosen != null && canConnect(chosen);
          return DesignDialog.selection(
            title: '选择配置',
            body: Padding(
              padding: const EdgeInsets.fromLTRB(
                DesignMetrics.dialogPadding,
                0,
                DesignMetrics.dialogPadding,
                DesignMetrics.dialogPadding,
              ),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Flexible(
                    child: SingleChildScrollView(
                      child: DesignGroup(
                        children: [
                          for (final item in configurations)
                            DesignRow(
                              title: configurationLabel(item),
                              subtitle: [
                                configurationIdentity(item),
                                if (item.version?.isNotEmpty != true)
                                  '无法核对配置版本',
                                if (GuiCapabilities.configurationProblem(item)
                                    case final String reason)
                                  reason,
                              ].join(' · '),
                              trailing: item == chosen
                                  ? const Icon(
                                      Icons.check,
                                      semanticLabel: '已选择',
                                    )
                                  : null,
                              onTap: canConnect(item)
                                  ? () => select(() => selection = item)
                                  : null,
                            ),
                        ],
                      ),
                    ),
                  ),
                  if (chosen != null && !enabled ||
                      !controller.capabilities.canChooseConfiguration ||
                      generation != controller.connectionGeneration ||
                      controller.sessionNeedsReset)
                    const DesignHelper('连接状态或配置已变化，请返回后重新选择。'),
                  const SizedBox(height: 12),
                  FilledButton(
                    onPressed: enabled
                        ? () => Navigator.pop(context, chosen)
                        : null,
                    child: const Text('连接'),
                  ),
                ],
              ),
            ),
          );
        },
      ),
    ),
  );
  if (target != null && context.mounted) {
    await controller.connectSelectedConfiguration(
      target,
      generation: generation,
    );
  }
}
