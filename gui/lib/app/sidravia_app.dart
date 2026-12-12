import 'package:sidravia_gui/shared/theme/design_motion.dart';
import 'package:sidravia_gui/features/configuration/connection_configuration_dialog.dart';
import 'package:sidravia_gui/shared/localization/app_locale.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

import 'dart:async';

import 'package:sidravia_gui/desktop/log_directory.dart';
import 'package:sidravia_gui/desktop/system_notifications.dart';
import 'package:sidravia_gui/desktop/connection_notifications.dart';

import 'package:sidravia_gui/features/announcements/school_announcement_window.dart';
import 'package:sidravia_gui/features/announcements/school_announcement_notifications.dart';

import 'package:flutter/material.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/preferences/gui_settings.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';
import 'package:sidravia_gui/desktop/tray_popover_contract.dart';
import 'package:sidravia_gui/connection/presentation/connection_presentation.dart';
import 'package:sidravia_gui/app/navigation/app_destination.dart';
import 'package:sidravia_gui/app/navigation/tray_navigation.dart';
import 'package:sidravia_gui/features/announcements/school_announcement_controller.dart';
import 'package:sidravia_gui/app/sidravia_shell.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:sidravia_gui/preferences/gui_preferences.dart';
import 'package:sidravia_gui/window/sidravia_window_frame.dart';
import 'package:sidravia_gui/platform/installation/installation_manager.dart';
import 'package:sidravia_gui/platform/update/update_check_process.dart';

class SidraviaApp extends StatefulWidget {
  const SidraviaApp({
    super.key,
    required this.controller,
    this.announcements,
    this.desktopPresence,
    this.appearance,
    this.systemNotifications,
    this.namespace = '',
  });
  final GuiController controller;
  final GuiPreferences? appearance;
  final SystemNotifications? systemNotifications;
  final String namespace;
  final SchoolAnnouncementController? announcements;
  final DesktopPresence? desktopPresence;

  @override
  State<SidraviaApp> createState() => _SidraviaAppState();
}

class _SidraviaAppState extends State<SidraviaApp> with WidgetsBindingObserver {
  late final _appearance = widget.appearance ?? GuiPreferences();
  final _messengerKey = GlobalKey<ScaffoldMessengerState>();
  final _navigatorKey = GlobalKey<NavigatorState>();
  final _shellKey = GlobalKey<SidraviaShellState>();
  final _logDirectory = DesktopLogDirectory();
  final _updateCheck = UpdateCheckProcess();
  late final _installationManager = createInstallationManager(
    updateCheck: _updateCheck,
  );
  late final SchoolAnnouncementController _announcements;
  late final _systemNotifications =
      widget.systemNotifications ?? SystemNotifications.disabled();
  late final ConnectionNotificationController _connectionNotifications;
  bool _exiting = false;
  bool _lifecycleVisible = true;
  bool _refocusPending = false;
  void _syncBusinessWindowVisibility() {
    widget.controller.setPresentationVisible(
      _lifecycleVisible && widget.desktopPresence?.isMainWindowVisible != false,
    );
  }

  GuiCloseBehavior? _lastCloseBehavior;
  bool? _lastStartHidden;
  final _windowObserver = SidraviaWindowObserver();
  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    didChangeAppLifecycleState(
      WidgetsBinding.instance.lifecycleState ?? AppLifecycleState.resumed,
    );
    _appearance.addListener(_syncDesktopPreferences);
    _syncDesktopPreferences();
    widget.controller.addListener(_handleControllerChanged);
    final manager = _installationManager;
    if (manager is UserServiceManager) {
      widget.controller.bindUserService(manager as UserServiceManager);
    }
    if (manager is StartupMigration) {
      unawaited(_migrateStartup(manager as StartupMigration));
    }
    _announcements =
        widget.announcements ??
        SchoolAnnouncementController(
          preferences: _appearance,
          desktop: widget.desktopPresence ?? DesktopPresence.disabled(),
          window: SchoolAnnouncementWindow.disabled(),
          notifications: SchoolAnnouncementNotifications.disabled(),
          startedAt: DateTime.now(),
        );
    _connectionNotifications = ConnectionNotificationController(
      preferences: _appearance,
      desktop: widget.desktopPresence ?? DesktopPresence.disabled(),
      notifications: _systemNotifications.slot(
        SystemNotificationCategory.connection,
      ),
      namespace: widget.namespace,
      startedAt: DateTime.now(),
      onActivate: (action, isCurrent) async {
        bool canNavigate() => mounted && !_exiting && isCurrent();
        if (!canNavigate()) return;
        await widget.desktopPresence?.restoreMain();
        final page = switch (action) {
          ConnectionNoticeAction.openConnection => AppPage.home,
          ConnectionNoticeAction.openDiagnostics => AppPage.diagnostics,
          ConnectionNoticeAction.restoreWindow => null,
        };
        if (page != null && canNavigate()) {
          await _shellKey.currentState?.navigateFromTray(
            page,
            isCurrent: canNavigate,
          );
        }
      },
    );
    unawaited(_connectionNotifications.start());
    _connectionNotifications.updateCapabilities(widget.controller.capabilities);
    _announcements.updateCapabilities(widget.controller.capabilities);
    unawaited(_announcements.start());
    unawaited(widget.controller.start());
    final desktop = widget.desktopPresence;
    if (desktop != null) {
      desktop.addListener(_syncBusinessWindowVisibility);
      _syncBusinessWindowVisibility();
      desktop.onExitRequested = _handleExitRequested;
      desktop.onMaintenanceExitRequested = () =>
          _handleExitRequested(maintenance: true);
      widget.controller.onMaintenancePrepare = _prepareMaintenance;
      widget.controller.onMaintenanceCommit = _commitMaintenance;
      desktop.onTrayAction = _handleTrayAction;
      desktop.onTrayUnavailable =
          _connectionNotifications.reportTrayUnavailable;
      _handleControllerChanged();
    }
  }

  Future<void> _migrateStartup(StartupMigration manager) async {
    try {
      await manager.migrateStartup();
    } on Object {
      if (mounted && !_exiting) {
        WidgetsBinding.instance.addPostFrameCallback((_) {
          _messengerKey.currentState?.showSnackBar(
            const SnackBar(content: Text('请在设置中确认自动启动状态。')),
          );
        });
      }
    }
    if (mounted && !_exiting) await widget.controller.refreshUserService();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    if (state == AppLifecycleState.resumed &&
        _refocusPending &&
        widget.desktopPresence?.isMainWindowVisible != false) {
      unawaited(widget.controller.refreshMachineService());
    }
    _refocusPending = state == AppLifecycleState.inactive && _lifecycleVisible;
    _lifecycleVisible =
        state != AppLifecycleState.hidden &&
        state != AppLifecycleState.paused &&
        state != AppLifecycleState.detached;
    _syncBusinessWindowVisibility();
  }

  void _handleControllerChanged() {
    _announcements.updateCapabilities(widget.controller.capabilities);
    _connectionNotifications.updateCapabilities(widget.controller.capabilities);
    _publishTrayPresentation();
  }

  void _publishTrayPresentation() {
    final desktop = widget.desktopPresence;
    if (desktop == null) return;
    final brightness =
        _appearance.value == ThemeMode.dark ||
        (_appearance.value == ThemeMode.system &&
            WidgetsBinding.instance.platformDispatcher.platformBrightness ==
                Brightness.dark);
    unawaited(
      desktop.publishTray(
        TrayPopoverData.fromPresentation(
          widget.controller.connectionPresentation,
          dark: brightness,
        ),
      ),
    );
  }

  Future<void> _handleTrayAction(TrayIntent intent) async {
    final controller = widget.controller;
    final desktop = widget.desktopPresence;
    bool same(GuiConnectionAction action) {
      final presentation = controller.connectionPresentation;
      return (presentation.primaryEnabled &&
              action.matches(presentation.primaryAction)) ||
          (presentation.secondaryEnabled &&
              action.matches(presentation.secondaryAction));
    }

    if (intent.kind == TrayIntentKind.exit) {
      await _handleExitRequested(fromTray: true);
      return;
    }
    if (intent.kind == TrayIntentKind.restoreMain) {
      await desktop?.restoreMain();
      return;
    }
    if (intent.kind == TrayIntentKind.connection) {
      final kind = intent.connectionAction;
      if (kind == null) return;
      final action = GuiConnectionAction(
        kind,
        intent.targetId,
        intent.generation,
        intent.configurationVersion,
      );
      if (!same(action)) {
        _publishTrayPresentation();
        return;
      }
      final accepted = await controller.performConnectionAction(action);
      if (!accepted && mounted) {
        _messengerKey.currentState?.showSnackBar(
          const SnackBar(content: Text('托盘操作已失效，请打开主界面查看当前状态。')),
        );
      }
      _publishTrayPresentation();
      return;
    }
    final action = trayNavigationAction(intent);
    if (action == null || !same(action)) {
      _publishTrayPresentation();
      return;
    }
    if (action.kind == GuiConnectionActionKind.addConfiguration &&
        !controller.capabilities.canCreate) {
      return;
    }
    if (action.kind == GuiConnectionActionKind.editConfiguration &&
        (action.targetId == null ||
            controller.capabilities.editableTarget(action.targetId!) == null)) {
      return;
    }
    final page = switch (action.kind) {
      GuiConnectionActionKind.addConfiguration ||
      GuiConnectionActionKind.editConfiguration => AppPage.configuration,
      GuiConnectionActionKind.chooseConfiguration => AppPage.home,
      GuiConnectionActionKind.showSettings => AppPage.settings,
      GuiConnectionActionKind.showDetails => AppPage.diagnostics,
      _ => null,
    };
    if (page == null) return;
    bool navigationStillAllowed() {
      if (!same(action)) return false;
      return switch (action.kind) {
        GuiConnectionActionKind.addConfiguration =>
          controller.capabilities.canCreate,
        GuiConnectionActionKind.editConfiguration =>
          action.targetId != null &&
              controller.capabilities.editableTarget(action.targetId!) != null,
        GuiConnectionActionKind.chooseConfiguration ||
        GuiConnectionActionKind.showSettings ||
        GuiConnectionActionKind.showDetails => true,
        _ => false,
      };
    }

    await desktop?.restoreMain();
    if (mounted && navigationStillAllowed()) {
      final moved =
          await _shellKey.currentState?.navigateFromTray(
            page,
            isCurrent: navigationStillAllowed,
          ) ??
          false;
      if (moved && action.kind == GuiConnectionActionKind.chooseConfiguration) {
        final shellContext = _shellKey.currentContext;
        if (shellContext != null &&
            shellContext.mounted &&
            navigationStillAllowed()) {
          await chooseConfigurationToConnect(shellContext, controller);
        }
      }
      if (!moved) {
        _messengerKey.currentState?.showSnackBar(
          const SnackBar(content: Text('已保留连接配置草稿。')),
        );
      }
    } else if (mounted) {
      _publishTrayPresentation();
    }
  }

  void _syncDesktopPreferences() {
    final desktop = widget.desktopPresence;
    if (desktop == null ||
        !desktop.enabled ||
        (_lastCloseBehavior == _appearance.closeBehavior &&
            _lastStartHidden == _appearance.startHidden)) {
      return;
    }
    _lastCloseBehavior = _appearance.closeBehavior;
    _lastStartHidden = _appearance.startHidden;
    unawaited(
      desktop.configurePreferences(
        closeBehavior: _lastCloseBehavior!,
        startHidden: _lastStartHidden!,
      ),
    );
  }

  Future<({bool accepted, bool visible})> _prepareMaintenance(
    MaintenanceStatus status,
  ) async {
    final desktop = widget.desktopPresence;
    final shell = _shellKey.currentState;
    if (!mounted || _exiting || desktop == null || shell == null) {
      return (accepted: false, visible: false);
    }
    final visible = await desktop.refreshMainWindowVisibility();
    if (!mounted) return (accepted: false, visible: false);
    final attached = widget.controller.attachedToHeadless;
    if (attached &&
        (visible != true ||
            !status.interactive ||
            status.interruptedOneShot == 0)) {
      return (accepted: false, visible: visible ?? false);
    }
    final approved =
        attached ||
        shell.canExitWithoutPrompt ||
        (status.interactive && visible == true && await shell.mayExit());
    if (!approved || !mounted) {
      return (accepted: false, visible: visible ?? false);
    }
    if (status.interactive &&
        visible == true &&
        status.interruptedOneShot > 0) {
      final accepted = await showDesignConfirmation(
        shell.context,
        title: const Text('继续更新？'),
        content: Text('本次更新将断开 ${status.interruptedOneShot} 条临时连接，更新完成后不会恢复。'),
      );
      return (accepted: accepted == true && mounted, visible: true);
    }
    return (accepted: true, visible: visible ?? false);
  }

  Future<void> _closeInstallation() async {
    await Future.wait<void>([
      _installationManager.close(),
      _updateCheck.close(),
    ]);
  }

  Future<void> _commitMaintenance() async {
    final desktop = widget.desktopPresence;
    if (!mounted || _exiting || desktop == null) return;
    _exiting = true;
    if (!await desktop.beginUpdateExit()) {
      _exiting = false;
      return;
    }
    await _closeInstallation();
    await _connectionNotifications.close();
    await widget.controller.exitAndDisconnect();
    await _announcements.close();
    await _systemNotifications.dispose();
    await _appearance.settled;
    await desktop.destroy();
  }

  Future<void> _handleExitRequested({
    bool maintenance = false,
    bool fromTray = false,
  }) async {
    final desktop = widget.desktopPresence;
    if (desktop == null || _exiting) return;
    if (widget.controller.maintenanceFrozen) {
      await desktop.cancelExit();
      return;
    }
    _exiting = true;
    var begun = false;
    try {
      final context = _navigatorKey.currentContext;
      if (!mounted || context == null || _shellKey.currentState == null) return;
      final shell = _shellKey.currentState!;
      final restoreForDraft =
          fromTray &&
          !shell.canExitWithoutPrompt &&
          desktop.isMainWindowVisible != true;
      if (restoreForDraft) {
        await desktop.restoreMain();
        if (!mounted || !context.mounted) return;
      }
      final mayExit = maintenance
          ? shell.canExitWithoutPrompt
          : await shell.mayExit();
      if (!mayExit || !mounted || !context.mounted) {
        return;
      }
      final active =
          widget.controller.busy ||
          (widget.controller.snapshot?.sessions.any(
                (s) => [
                  SessionState.authenticated,
                  SessionState.authenticating,
                  SessionState.waitingForNetwork,
                  SessionState.waitingBeforeRetry,
                ].contains(s.state),
              ) ??
              false);
      if (active && widget.controller.ownsDesktopBackend && !maintenance) {
        if (fromTray &&
            !restoreForDraft &&
            desktop.isMainWindowVisible != true) {
          await desktop.restoreMain();
          if (!mounted || !context.mounted) return;
        }
        final approved = await showDialog<bool>(
          context: context,
          builder: (context) => DesignConfirmationDialog(
            title: const Text('断开连接并退出？'),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(context, false),
                child: const Text('取消'),
              ),
              FilledButton(
                onPressed: () => Navigator.pop(context, true),
                child: const Text('断开并退出'),
              ),
            ],
          ),
        );
        if (approved != true || !mounted) return;
      }
      if (!await desktop.beginExit()) {
        _messengerKey.currentState?.showSnackBar(
          SnackBar(content: Text(desktop.feedback ?? '暂时无法退出，连接保持不变。')),
        );
        return;
      }
      begun = true;
      await _closeInstallation();
      await _connectionNotifications.close();
      await widget.controller.exitAndDisconnect();
      await _announcements.close();
      await _systemNotifications.dispose();
      await _appearance.settled;
      await desktop.destroy();
    } finally {
      if (!begun) {
        await desktop.cancelExit();
        _exiting = false;
      }
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    widget.controller.removeListener(_handleControllerChanged);
    _announcements.dispose();
    _connectionNotifications.dispose();
    unawaited(_closeNotifications());
    unawaited(_logDirectory.close());
    unawaited(_closeInstallation());
    final desktop = widget.desktopPresence;
    if (desktop != null) {
      desktop.removeListener(_syncBusinessWindowVisibility);
      desktop.onExitRequested = null;
      desktop.onMaintenanceExitRequested = null;
      widget.controller.onMaintenancePrepare = null;
      widget.controller.onMaintenanceCommit = null;
      desktop.onTrayAction = null;
      desktop.onTrayUnavailable = null;
      desktop.dispose();
    }
    widget.controller.dispose();
    _appearance.removeListener(_syncDesktopPreferences);
    _appearance.dispose();
    super.dispose();
  }

  Future<void> _closeNotifications() async {
    await _announcements.close();
    await _connectionNotifications.close();
    await _systemNotifications.dispose();
  }

  @override
  Widget build(BuildContext context) => GuiPreferencesScope(
    appearance: _appearance,
    child: ValueListenableBuilder<ThemeMode>(
      valueListenable: _appearance,
      builder: (context, mode, _) => MaterialApp(
        locale: AppLocale.locale,
        supportedLocales: AppLocale.supportedLocales,
        localizationsDelegates: AppLocale.delegates,
        scaffoldMessengerKey: _messengerKey,
        navigatorKey: _navigatorKey,
        title: 'Sidravia',
        navigatorObservers: [_windowObserver],
        debugShowCheckedModeBanner: false,
        theme: AppTheme.forView(context, Brightness.light, _appearance.palette),
        darkTheme: AppTheme.forView(
          context,
          Brightness.dark,
          _appearance.palette,
        ),
        themeAnimationDuration: DesignMotion.themeDuration(context),
        themeMode: mode,
        builder: (context, child) {
          WidgetsBinding.instance.addPostFrameCallback((_) {
            if (mounted) _publishTrayPresentation();
          });
          return child ?? const SizedBox.shrink();
        },
        home: SidraviaWindowFrame(
          child: AnimatedBuilder(
            animation: widget.controller,
            builder: (context, _) => ExcludeFocus(
              excluding: widget.controller.maintenanceFrozen,
              child: AbsorbPointer(
                absorbing: widget.controller.maintenanceFrozen,
                child: SidraviaShell(
                  key: _shellKey,
                  desktopPresence: widget.desktopPresence,
                  controller: widget.controller,
                  announcements: _announcements,
                  connectionNotifications: _connectionNotifications,
                  integrationManager: _installationManager,
                  onOpenLogDirectory: _logDirectory.supported
                      ? _logDirectory.open
                      : null,
                ),
              ),
            ),
          ),
        ),
      ),
    ),
  );
}
