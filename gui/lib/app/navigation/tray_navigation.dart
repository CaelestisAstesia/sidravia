import 'package:sidravia_gui/connection/presentation/connection_presentation.dart';
import 'package:sidravia_gui/desktop/tray_popover_contract.dart';

GuiConnectionAction? trayNavigationAction(TrayIntent intent) =>
    switch (intent.kind) {
      TrayIntentKind.addConfiguration => const GuiConnectionAction(
        GuiConnectionActionKind.addConfiguration,
      ),
      TrayIntentKind.editConfiguration => GuiConnectionAction(
        GuiConnectionActionKind.editConfiguration,
        intent.targetId,
      ),
      TrayIntentKind.chooseConfiguration => const GuiConnectionAction(
        GuiConnectionActionKind.chooseConfiguration,
      ),
      TrayIntentKind.showSettings => const GuiConnectionAction(
        GuiConnectionActionKind.showSettings,
      ),
      TrayIntentKind.showDetails => const GuiConnectionAction(
        GuiConnectionActionKind.showDetails,
      ),
      _ => null,
    };
