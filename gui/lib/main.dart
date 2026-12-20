import 'package:sidravia_gui/licensing/bundled_font_licenses.dart';
import 'package:sidravia_gui/bootstrap/process_gui_bootstrap.dart';

import 'dart:io';

import 'package:sidravia_gui/features/announcements/school_announcement_controller.dart';
import 'package:sidravia_gui/features/announcements/school_announcement_window.dart';
import 'package:sidravia_gui/features/announcements/school_announcement_notifications.dart';

import 'package:sidravia_gui/platform/settings/gui_settings_storage.dart';
import 'package:sidravia_gui/preferences/gui_preferences.dart';

import 'package:flutter/widgets.dart';
import 'package:sidravia_gui/app/sidravia_app.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';
import 'package:sidravia_gui/desktop/system_notifications.dart';
import 'package:sidravia_gui/platform/paths/product_namespace.dart';
import 'package:sidravia_gui/platform/sidravia_platform.dart';

Future<void> main([List<String> args = const []]) async {
  if (args.any(
        (argument) => !const {
          '--start-hidden',
          '--start-visible',
          '--skip-auto-login',
        }.contains(argument),
      ) ||
      args.toSet().length != args.length ||
      (args.contains('--start-hidden') && args.contains('--start-visible'))) {
    exit(2);
  }
  WidgetsFlutterBinding.ensureInitialized();
  final rawNamespace = Platform.environment['SIDRAVIA_NAMESPACE'];
  final namespace = validateProductNamespace(rawNamespace);
  if (namespace == null) exit(2);
  // GuiPreferences restoration is independent of bootstrap/IPC readiness.
  late final GuiPreferences appearance;
  var portable = false;
  try {
    final settings = await productionGuiSettings(namespace: namespace);
    portable = settings.portable;
    appearance = GuiPreferences(store: settings.store);
  } on Object {
    appearance = GuiPreferences(store: UnavailableGuiSettingsStore());
  }
  await appearance.initialize();
  final platform = SidraviaPlatform.detect(namespace: namespace);
  final desktop = platform.desktopPresence;
  final disposition = await desktop.initialize();
  if (disposition == DesktopPresenceDisposition.activatedExisting) {
    desktop.dispose();
    exit(0);
  }
  await desktop.configurePreferences(
    closeBehavior: appearance.closeBehavior,
    startHidden:
        !args.contains('--start-visible') &&
        (args.contains('--start-hidden') || appearance.startHidden),
  );
  registerBundledFontLicenses();
  final skipAutoLogin = args.contains('--skip-auto-login');
  final recoveryOperation =
      Platform.environment['SIDRAVIA_MSI_RECOVERY_OPERATION'];
  final resumeBackend =
      Platform.isWindows &&
      skipAutoLogin &&
      recoveryOperation != null &&
      RegExp(r'^[0-9a-f]{32}$').hasMatch(recoveryOperation);
  final startedAt = DateTime.now();
  final notifications = SystemNotifications();
  runApp(
    SidraviaApp(
      controller: GuiController(
        portable: portable,
        connector: platform.connectIpc,
        bootstrapper: platform.supportsLocalBootstrap
            ? ProcessGuiBootstrap(
                logLevel: () => appearance.logLevel,
                startOnOpen: appearance.startBackend,
                skipAutoLogin: skipAutoLogin && !resumeBackend,
                msiRecoveryOperation: resumeBackend ? recoveryOperation : null,
              )
            : platform.bootstrapper,
      ),
      announcements: SchoolAnnouncementController(
        preferences: appearance,
        desktop: desktop,
        window: SchoolAnnouncementWindow(),
        notifications: SchoolAnnouncementNotifications.shared(notifications),
        namespace: namespace,
        startedAt: startedAt,
      ),
      systemNotifications: notifications,
      namespace: namespace,
      desktopPresence: desktop,
      appearance: appearance,
    ),
  );
}
