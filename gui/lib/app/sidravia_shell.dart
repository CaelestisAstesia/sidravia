import 'package:sidravia_gui/shared/theme/design_motion.dart';
import 'package:flutter/material.dart';

import 'navigation/desktop_sidebar.dart';
import '../shared/widgets/desktop_layout.dart';

import 'package:sidravia_gui/desktop/desktop_presence.dart';
import 'package:sidravia_gui/desktop/connection_notifications.dart';
import 'package:flutter/services.dart';
import 'package:sidravia_gui/app/navigation/app_destination.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/features/diagnostics/connection_diagnostics_page.dart';
import 'package:sidravia_gui/features/announcements/school_announcement_controller.dart';
import 'package:sidravia_gui/features/configuration/configuration_page.dart';
import 'package:sidravia_gui/features/configuration/configuration_catalog_page.dart';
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
  String? _editConfigurationId;
  bool _editorFromCatalog = false;
  bool get _editingConfiguration =>
      _createConfiguration || _editConfigurationId != null;
  var _configurationKey = GlobalKey<ConfigurationPageState>();
  final _history = <AppPage>[];

  bool get canExitWithoutPrompt =>
      _configurationKey.currentState?.canExitWithoutPrompt ?? true;

  Future<bool> mayExit() async =>
      !_editingConfiguration ||
      await (_configurationKey.currentState?.mayLeave(waitForSave: true) ??
          Future.value(false));

  Future<bool> navigateFromTray(
    AppPage page, {
    bool Function()? isCurrent,
  }) async {
    if (!mounted || isCurrent?.call() == false) return false;
    if (_editingConfiguration &&
        page != AppPage.configuration &&
        !await (_configurationKey.currentState?.mayLeave() ??
            Future.value(false))) {
      return false;
    }
    if (!mounted || isCurrent?.call() == false) return false;
    _go(page);
    return true;
  }

  void _go(AppPage page) {
    if (_page == page) return;
    setState(() {
      if (_wide && page != AppPage.diagnostics) {
        _history.clear();
        if (page != AppPage.home) _history.add(AppPage.home);
      } else {
        _history.add(_page);
      }
      _page = page;
      _createConfiguration = false;
      _editConfigurationId = null;
      _editorFromCatalog = false;
    });
    if (page == AppPage.configuration && _wide) _openDesktopTarget();
    _syncBusinessVisibility();
  }

  bool _wide = false;

  void _openDesktopTarget() {
    final caps = widget.controller.capabilities;
    if (!caps.catalogReady) return;
    final items = caps.snapshot!.configurations;
    final target =
        caps.selectedConfiguration ?? caps.configuration ?? items.firstOrNull;
    if (target == null
        ? !caps.canCreate
        : caps.editableTarget(target.id) == null) {
      return;
    }
    _openConfigurationEditor(id: target?.id);
  }

  Future<void> _browse(String? id) async {
    final key = _configurationKey;
    if (_editingConfiguration &&
        !(await key.currentState?.mayLeave() ?? false)) {
      return;
    }
    if (!mounted ||
        key != _configurationKey ||
        _page != AppPage.configuration) {
      return;
    }
    final caps = widget.controller.capabilities;
    if (id == null
        ? !caps.canCreate
        : caps.editableTarget(id) == null || widget.controller.busy) {
      return;
    }
    _openConfigurationEditor(id: id);
  }

  void _syncBusinessVisibility() =>
      widget.controller.setBusinessViewVisible(_page == AppPage.home);

  void _requestBack() {
    if (_editingConfiguration) {
      _configurationKey.currentState?.requestLeave();
    } else {
      _back();
    }
  }

  void _openHomeConfiguration(AppPage page) {
    _go(page);
    if (page != AppPage.configuration || _wide) return;
    final caps = widget.controller.capabilities;
    final configurations = caps.snapshot?.configurations;
    if (caps.catalogReady && configurations!.length <= 1) {
      _openConfigurationEditor(
        id: configurations.singleOrNull?.id,
        fromCatalog: false,
      );
    }
  }

  void _openConfigurationEditor({String? id, bool fromCatalog = true}) {
    setState(() {
      _configurationKey = GlobalKey<ConfigurationPageState>();
      _editConfigurationId = id;
      _createConfiguration = id == null;
      _editorFromCatalog = fromCatalog;
    });
  }

  void _closeConfigurationEditor() {
    final fromCatalog = _editorFromCatalog;
    setState(() {
      _editConfigurationId = null;
      _createConfiguration = false;
      _editorFromCatalog = false;
    });
    if (!fromCatalog || _wide) _back();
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
            child: LayoutBuilder(
              builder: (context, box) {
                _wide = DesktopLayout.fits(context, box.maxWidth);
                return AnimatedBuilder(
                  animation: Listenable.merge([
                    widget.controller,
                    widget.controller.presentationClock,
                    if (widget.announcements != null) widget.announcements!,
                  ]),
                  builder: (context, _) {
                    final wide = _wide;
                    final content = switch (_page) {
                      AppPage.home => HomePage(
                        controller: widget.controller,
                        announcements: widget.announcements,
                        connectionNotifications: widget.connectionNotifications,
                        desktopPresence: widget.desktopPresence,
                        onNavigate: _openHomeConfiguration,
                      ),
                      AppPage.settings => SettingsPage(
                        createIntegrationManager:
                            widget.createIntegrationManager,
                        integrationManager: widget.integrationManager,
                        updateCheck: widget.updateCheck,
                        desktopPresence: widget.desktopPresence,
                        controller: widget.controller,
                        onNavigate: _go,
                        onBack: _back,
                      ),
                      AppPage.configuration =>
                        _editingConfiguration
                            ? ConfigurationPage(
                                key: _configurationKey,
                                onBrowse: wide ? _browse : null,
                                createNew: _createConfiguration,
                                configurationId: _editConfigurationId,
                                fromCatalog: _editorFromCatalog,
                                controller: widget.controller,
                                onBack: _closeConfigurationEditor,
                              )
                            : ConfigurationCatalogPage(
                                controller: widget.controller,
                                onBack: _back,
                                onAdd: _openConfigurationEditor,
                                onEdit: (id) =>
                                    _openConfigurationEditor(id: id),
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
                                onManagedAction: widget
                                    .controller
                                    .performManagedServiceAction,
                                machineService:
                                    widget.controller.machineService,
                                onServiceChanged:
                                    widget.controller.refreshManagedMode,
                              )
                            : null,
                        onBack: _back,
                      ),
                    };
                    return DesktopLayout(
                      enabled: wide,
                      child: Row(
                        crossAxisAlignment: CrossAxisAlignment.stretch,
                        children: [
                          if (wide)
                            DesktopSidebar(
                              page: _page,
                              onSelect: (target) {
                                if (target != _page) {
                                  navigateFromTray(target);
                                }
                              },
                            ),
                          Expanded(
                            key: const ValueKey('workspace'),
                            // Only the incoming page lives here. Retaining the
                            // outgoing editor would also retain its focus and keys.
                            child: TweenAnimationBuilder<double>(
                              key: ValueKey((_page, _editingConfiguration)),
                              duration: DesignMotion.duration(context),
                              tween: Tween(begin: .72, end: 1),
                              curve: Curves.easeOut,
                              builder: (context, opacity, child) =>
                                  Opacity(opacity: opacity, child: child),
                              child: content,
                            ),
                          ),
                        ],
                      ),
                    );
                  },
                );
              },
            ),
          ),
        ),
      ),
    ),
  );
}
