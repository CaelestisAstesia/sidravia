import 'package:flutter/material.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';
import 'package:sidravia_gui/desktop/connection_notifications.dart';
import 'package:flutter/services.dart';
import 'package:sidravia_gui/app/navigation/app_destination.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/features/diagnostics/connection_diagnostics_page.dart';
import 'package:sidravia_gui/features/announcements/school_announcement_controller.dart';
import 'package:sidravia_gui/features/configuration/configuration_page.dart';
import 'package:sidravia_gui/features/home/home_page.dart';
import 'package:sidravia_gui/features/settings/settings_page.dart';
import 'package:sidravia_gui/features/settings/integration_settings.dart';
import 'package:sidravia_gui/platform/installation/installation_manager.dart';
import 'package:sidravia_gui/platform/update/update_check_process.dart';

class SidraviaShell extends StatefulWidget {
  const SidraviaShell({
    super.key,
    required this.controller,
    this.announcements,
    this.connectionNotifications,
    this.desktopPresence,
    this.onOpenLogDirectory,
    this.createIntegrationManager,
    this.integrationManager,
    this.updateCheck,
    this.websiteLatencyEnabled = true,
  });
  final GuiController controller;
  final bool websiteLatencyEnabled;
  final SchoolAnnouncementController? announcements;
  final ConnectionNotificationController? connectionNotifications;
  final DesktopPresence? desktopPresence;
  final Future<bool> Function()? onOpenLogDirectory;
  final InstallationManager Function()? createIntegrationManager;
  final InstallationManager? integrationManager;
  final UpdateCheckProcess? updateCheck;

  @override
  State<SidraviaShell> createState() => SidraviaShellState();
}

class SidraviaShellState extends State<SidraviaShell> {
  AppPage _page = AppPage.home;
  bool _createConfiguration = false;
  final _configurationKey = GlobalKey<ConfigurationPageState>();
  final _history = <AppPage>[];

  bool get canExitWithoutPrompt =>
      _configurationKey.currentState?.canExitWithoutPrompt ?? true;

  Future<bool> mayExit() async =>
      _page != AppPage.configuration ||
      await (_configurationKey.currentState?.mayLeave(waitForSave: true) ??
          Future.value(false));

  Future<bool> navigateFromTray(
    AppPage page, {
    bool Function()? isCurrent,
  }) async {
    if (!mounted || isCurrent?.call() == false) return false;
    if (_page == AppPage.configuration &&
        page != AppPage.configuration &&
        !await (_configurationKey.currentState?.mayLeave() ??
            Future.value(false))) {
      return false;
    }
    if (!mounted || isCurrent?.call() == false) return false;
    _go(page);
    return true;
  }

  void _go(AppPage page, {bool createConfiguration = false}) {
    if (_page == page) return;
    setState(() {
      _history.add(_page);
      _page = page;
      _createConfiguration = createConfiguration;
    });
    _syncBusinessVisibility();
  }

  void _syncBusinessVisibility() =>
      widget.controller.setBusinessViewVisible(_page == AppPage.home);

  void _requestBack() {
    if (_page == AppPage.configuration) {
      _configurationKey.currentState?.requestLeave();
    } else {
      _back();
    }
  }

  void _saved() {
    setState(() {
      _history.clear();
      _page = AppPage.home;
    });
    _syncBusinessVisibility();
  }

  void _back() {
    setState(
      () => _page = _history.isEmpty ? AppPage.home : _history.removeLast(),
    );
    _syncBusinessVisibility();
  }

  @override
  Widget build(BuildContext context) => CallbackShortcuts(
    bindings: {
      const SingleActivator(LogicalKeyboardKey.escape): () {
        if (_page != AppPage.home) _requestBack();
      },
      const SingleActivator(LogicalKeyboardKey.arrowLeft, alt: true): () {
        if (_page != AppPage.home) _requestBack();
      },
    },
    child: PopScope(
      canPop: _page == AppPage.home,
      onPopInvokedWithResult: (didPop, result) {
        if (!didPop) _requestBack();
      },
      child: Focus(
        autofocus: true,
        child: Scaffold(
          body: SafeArea(
            child: AnimatedBuilder(
              animation: Listenable.merge([
                widget.controller,
                widget.controller.presentationClock,
                if (widget.announcements != null) widget.announcements!,
              ]),
              builder: (context, _) => switch (_page) {
                AppPage.home => HomePage(
                  controller: widget.controller,
                  announcements: widget.announcements,
                  connectionNotifications: widget.connectionNotifications,
                  desktopPresence: widget.desktopPresence,
                  onNavigate: _go,
                ),
                AppPage.settings => SettingsPage(
                  createIntegrationManager: widget.createIntegrationManager,
                  integrationManager: widget.integrationManager,
                  updateCheck: widget.updateCheck,
                  desktopPresence: widget.desktopPresence,
                  controller: widget.controller,
                  onNavigate: _go,
                  onAddConfiguration: () =>
                      _go(AppPage.configuration, createConfiguration: true),
                  onBack: _back,
                ),
                AppPage.configuration => ConfigurationPage(
                  key: _configurationKey,
                  createNew: _createConfiguration,
                  onSaved: _saved,
                  controller: widget.controller,
                  onBack: _back,
                ),
                AppPage.diagnostics => ConnectionDiagnosticsPage(
                  websiteLatencyEnabled: widget.websiteLatencyEnabled,
                  onOpenLogDirectory: widget.onOpenLogDirectory,
                  controller: widget.controller,
                  userServiceMaintenance:
                      widget.integrationManager is UserServiceManager
                      ? IntegrationSettings(
                          manager: widget.integrationManager,
                          advancedOnly: true,
                          onManagedAction:
                              widget.controller.performManagedServiceAction,
                          onServiceChanged:
                              widget.controller.refreshManagedMode,
                        )
                      : null,
                  onBack: _back,
                ),
              },
            ),
          ),
        ),
      ),
    ),
  );
}
