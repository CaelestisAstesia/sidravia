import 'package:flutter/material.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';
import 'package:sidravia_gui/shared/widgets/insecure_storage_confirmation.dart';

import 'connection_configuration_dialog.dart';

Future<bool> confirmConfigurationRemoval(
  BuildContext context,
  GuiController controller,
  ConfigurationSummary target,
) async {
  final version = target.version;
  if (version == null || version.isEmpty) return false;
  final generation = controller.connectionGeneration;
  final confirmed = await showDesignConfirmation(
    context,
    dangerous: true,
    title: const Text('删除连接配置？'),
    content: Text(
      '将删除「${configurationLabel(target)}」（${configurationIdentity(target)}）'
      '以及已保存的凭据。',
    ),
  );
  if (confirmed != true ||
      !context.mounted ||
      controller.connectionGeneration != generation) {
    return false;
  }
  return controller.deleteConfiguration(
    target.id,
    expectedVersion: version,
    onInsecureStorageConfirmation: (operation) => context.mounted
        ? confirmInsecureStorage(context, operation)
        : Future.value(false),
  );
}
