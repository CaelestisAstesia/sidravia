import 'package:sidravia_gui/shared/theme/design_metrics.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:sidravia_gui/features/settings/project_settings.dart';
import 'package:sidravia_gui/shared/widgets/core_restart_dialog.dart';
import 'package:sidravia_gui/shared/widgets/insecure_storage_confirmation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/foundation.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';
import 'package:sidravia_gui/preferences/gui_settings.dart';
import 'package:sidravia_gui/app/navigation/app_destination.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/connection/state/gui_capabilities.dart';
import 'package:sidravia_gui/preferences/gui_preferences.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

import 'package:sidravia_gui/platform/installation/installation_manager.dart';
import 'package:sidravia_gui/platform/update/update_check_process.dart';

import 'integration_settings.dart';
import 'settings_dropdown.dart';

part 'settings_controls.dart';

class SettingsPage extends StatelessWidget {
  const SettingsPage({
    super.key,
    required this.controller,
    required this.onNavigate,
    required this.onBack,
    this.desktopPresence,
    this.createIntegrationManager,
    this.integrationManager,
    this.updateCheck,
  });
  final GuiController controller;
  final DesktopPresence? desktopPresence;
  final InstallationManager Function()? createIntegrationManager;
  final InstallationManager? integrationManager;
  final UpdateCheckProcess? updateCheck;
  final ValueChanged<AppPage> onNavigate;
  final VoidCallback onBack;
  @override
  Widget build(BuildContext context) {
    final c = controller.capabilities.configuration;
    final appearance = GuiPreferencesScope.maybeOf(context);
    final mode = appearance?.value ?? ThemeMode.system;
    final desktopEnabled =
        appearance != null && (desktopPresence?.enabled ?? false);
    final showIntegration = desktopEnabled || createIntegrationManager != null;
    final preferencesReason = appearance == null ? '设置尚未就绪' : null;
    final trayReason = preferencesReason ?? (kIsWeb ? '浏览器预览不支持托盘' : '托盘当前不可用');
    final connectionReason = shortUiText(
      controller.capabilities.settingsDisabledReason ?? '请先添加连接配置',
    );
    Widget applicationGroup({
      List<Widget> startupRows = const [],
      Widget? path,
      Widget? update,
      Widget? cleanup,
    }) => Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const DesignSectionTitle('常规'),
        DesignGroup(
          children: [
            DesignRow(
              key: const ValueKey('appearance-row'),
              title: '外观模式',
              subtitle: preferencesReason,
              trailing: AppearanceSelector(
                value: mode,
                onChanged: appearance == null
                    ? null
                    : (value) => appearance.value = value,
              ),
            ),
            DesignRow(
              title: '通知提醒',
              subtitle: preferencesReason,
              trailing: SettingsDropdown<GuiNotificationMode>(
                frameKey: const ValueKey('notification-mode-frame'),
                dropdownKey: const ValueKey('notification-mode-selector'),
                value:
                    appearance?.notificationMode ??
                    GuiNotificationMode.abnormal,
                labels: const {
                  GuiNotificationMode.silent: '不提醒',
                  GuiNotificationMode.abnormal: '常规成功除外',
                  GuiNotificationMode.all: '全部提醒',
                },
                onChanged: appearance == null
                    ? null
                    : (value) => appearance.notificationMode = value,
              ),
            ),
          ],
        ),
        const SizedBox(height: 24),
        const DesignSectionTitle('启动与窗口行为'),
        DesignGroup(
          children: [
            ...startupRows,
            if (desktopEnabled)
              DesignRow(
                title: '打开图形界面时自动启动后台',
                trailing: DesignSwitch(
                  label: '打开图形界面时自动启动后台',
                  value: appearance.startBackend,
                  onChanged: (value) => appearance.startBackend = value,
                ),
              ),
            DesignRow(
              key: const ValueKey('start-hidden-row'),
              title: '图形界面启动时隐藏到托盘',
              subtitle: desktopEnabled ? null : trayReason,
              trailing: DesignSwitch(
                key: const ValueKey('start-hidden-switch'),
                label: '图形界面启动时隐藏到托盘',
                value: appearance?.startHidden ?? false,
                onChanged: desktopEnabled
                    ? (v) => appearance.startHidden = v
                    : null,
              ),
            ),
            DesignRow(
              title: '关闭主窗口',
              subtitle: desktopEnabled ? null : trayReason,
              trailing: SettingsDropdown<GuiCloseBehavior>(
                frameKey: const ValueKey('close-behavior-frame'),
                dropdownKey: const ValueKey('close-behavior-selector'),
                value: appearance?.closeBehavior ?? GuiCloseBehavior.hideToTray,
                labels: const {
                  GuiCloseBehavior.hideToTray: '隐藏到托盘',
                  GuiCloseBehavior.exit: '退出程序',
                },
                onChanged: desktopEnabled
                    ? (v) => appearance.closeBehavior = v
                    : null,
              ),
            ),
            ?path,
          ],
        ),
        const SizedBox(height: 24),
        const DesignSectionTitle('诊断与更多信息'),
        DesignGroup(
          children: [
            _LogLevelSettingRow(
              key: const ValueKey('log-level-row'),
              controls: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  if (appearance != null &&
                      controller.runningLogLevel != null &&
                      appearance.logLevel != controller.runningLogLevel) ...[
                    Tooltip(
                      message:
                          coreRestartUnavailableReason(controller) ?? '重启核心',
                      child: OutlinedButton(
                        style: AppButtonStyles.inlineAction(context),
                        onPressed: controller.canRestartCore
                            ? () => confirmCoreRestart(
                                context,
                                controller,
                                appearance.logLevel,
                              )
                            : null,
                        child: const Text('重启核心'),
                      ),
                    ),
                    const SizedBox(width: 8),
                  ],
                  SettingsDropdown<String>(
                    frameKey: const ValueKey('log-level-frame'),
                    dropdownKey: const ValueKey('log-level-selector'),
                    value: appearance?.logLevel ?? 'debug',
                    labels: const {
                      'info': 'INFO',
                      'debug': 'DEBUG',
                      'trace': 'TRACE',
                    },
                    onChanged: appearance == null || controller.busy
                        ? null
                        : (value) async {
                            if (value == 'trace') {
                              final accepted = await showDialog<bool>(
                                context: context,
                                builder: (c) => DesignConfirmationDialog(
                                  title: const Text('开启详细日志？'),
                                  content: const Text(
                                    '详细日志包含协议数据报，可能含有账号和认证信息。仅建议排障时开启，请谨慎分享日志。',
                                  ),
                                  actions: [
                                    TextButton(
                                      onPressed: () => Navigator.pop(c, false),
                                      child: const Text('取消'),
                                    ),
                                    TextButton(
                                      onPressed: () => Navigator.pop(c, true),
                                      child: const Text('开启'),
                                    ),
                                  ],
                                ),
                              );
                              if (accepted != true) return;
                            }
                            if (context.mounted) {
                              appearance.logLevel = value;
                            }
                          },
                  ),
                ],
              ),
            ),
            DesignRow(
              title: '连接与诊断',
              subtitle: '核心、会话与故障信息',
              onTap: () => onNavigate(AppPage.diagnostics),
            ),
            ?update,
            ?cleanup,
            ...projectSettingsRows(
              context,
              version: controller.snapshot?.daemon.productVersion ?? '暂不可用',
            ),
          ],
        ),
      ],
    );
    return ListenableBuilder(
      listenable: desktopPresence ?? const AlwaysStoppedAnimation(false),
      builder: (context, _) => DesignPage(
        maxWidth: 720,
        horizontalPadding: 24,
        children: [
          DesignHeader(title: '设置', onBack: onBack),
          const DesignSectionTitle('连接'),
          DesignGroup(
            children: [
              DesignRow(
                title: '连接配置',
                subtitle:
                    controller.capabilities.canEditAutoLogin ||
                        controller.capabilities.capability ==
                            GuiCapabilityState.multipleConfigurations
                    ? controller.capabilities.configurationDescription
                    : controller.capabilities.settingsDisabledReason ??
                          controller.capabilities.configurationDescription,
                onTap: () => onNavigate(AppPage.configuration),
              ),
              DesignRow(
                key: const ValueKey('auto-login-row'),
                title: '启动时自动登录',
                subtitle: '启动Sidravia后自动开始认证',
                trailing: Tooltip(
                  message: c != null && controller.capabilities.canEditAutoLogin
                      ? '启动时自动登录'
                      : connectionReason,
                  child: DesignSwitch(
                    key: const ValueKey('auto-login-switch'),
                    label: '启动时自动登录',
                    value: c?.autoLogin ?? false,
                    onChanged:
                        c != null && controller.capabilities.canEditAutoLogin
                        ? (value) => controller.setAutoLogin(
                            configurationId: c.id,
                            autoLogin: value,
                            onInsecureStorageConfirmation: (operation) =>
                                confirmInsecureStorage(context, operation),
                          )
                        : null,
                  ),
                ),
              ),
              DesignRow(
                key: const ValueKey('auto-reconnect-row'),
                title: '自动重连',
                subtitle: '连接中断后自动尝试重新认证',
                trailing: Tooltip(
                  message:
                      c != null && controller.capabilities.canEditAutoReconnect
                      ? '自动重连'
                      : connectionReason,
                  child: DesignSwitch(
                    key: const ValueKey('auto-reconnect-switch'),
                    label: '自动重连',
                    value: c?.autoReconnect ?? false,
                    onChanged:
                        c != null &&
                            controller.capabilities.canEditAutoReconnect
                        ? (value) => controller.setAutoReconnect(
                            configurationId: c.id,
                            autoReconnect: value,
                            onInsecureStorageConfirmation: (operation) =>
                                confirmInsecureStorage(context, operation),
                          )
                        : null,
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 24),
          const DesignSectionTitle('公告'),
          DesignGroup(
            children: [
              _AnnouncementSelector<GuiAnnouncementFrequency>(
                dropdownKey: const ValueKey('announcement-frequency-selector'),
                label: '自动显示公告',
                helper: switch (appearance?.announcementFrequency ??
                    GuiAnnouncementFrequency.dailyFirstConnection) {
                  GuiAnnouncementFrequency.everyConnection => '连接成功后显示公告',
                  GuiAnnouncementFrequency.dailyFirstConnection => null,
                  GuiAnnouncementFrequency.manualOnly => '需要时手动查看',
                },
                value:
                    appearance?.announcementFrequency ??
                    GuiAnnouncementFrequency.dailyFirstConnection,
                options: const [
                  (GuiAnnouncementFrequency.everyConnection, '每次连接成功后'),
                  (GuiAnnouncementFrequency.dailyFirstConnection, '每天首次连接成功后'),
                  (GuiAnnouncementFrequency.manualOnly, '仅手动查看'),
                ],
                onChanged: appearance == null
                    ? null
                    : (value) => appearance.announcementFrequency = value,
              ),
              if ((appearance?.announcementFrequency ??
                      GuiAnnouncementFrequency.dailyFirstConnection) !=
                  GuiAnnouncementFrequency.manualOnly)
                _AnnouncementSelector<GuiHiddenAnnouncementBehavior>(
                  dropdownKey: const ValueKey(
                    'hidden-announcement-behavior-selector',
                  ),
                  label: '主窗口隐藏时',
                  helper: switch (appearance?.hiddenAnnouncementBehavior ??
                      GuiHiddenAnnouncementBehavior.notify) {
                    GuiHiddenAnnouncementBehavior.notify =>
                      appearance?.notificationMode == GuiNotificationMode.silent
                          ? '系统通知已关闭，可在首页查看公告'
                          : null,
                    GuiHiddenAnnouncementBehavior.onRestore => '恢复主窗口时显示公告',
                    GuiHiddenAnnouncementBehavior.showImmediately =>
                      '可在主窗口隐藏时直接查看公告',
                  },
                  value:
                      appearance?.hiddenAnnouncementBehavior ??
                      GuiHiddenAnnouncementBehavior.notify,
                  options: const [
                    (GuiHiddenAnnouncementBehavior.showImmediately, '直接显示公告'),
                    (GuiHiddenAnnouncementBehavior.notify, '发送系统通知点击查看'),
                    (GuiHiddenAnnouncementBehavior.onRestore, '恢复主窗口时显示'),
                  ],
                  onChanged: appearance == null
                      ? null
                      : (value) =>
                            appearance.hiddenAnnouncementBehavior = value,
                ),
            ],
          ),
          const SizedBox(height: 24),
          if (showIntegration || (desktopPresence?.supported ?? false))
            IntegrationSettings(
              manager: integrationManager,
              onManagedAction: controller.performManagedServiceAction,
              onServiceChanged: controller.refreshManagedMode,
              createManager:
                  createIntegrationManager ??
                  () => createInstallationManager(updateCheck: updateCheck),
              builder: (startupRows, path, update, cleanup) => applicationGroup(
                startupRows: showIntegration ? startupRows : const [],
                path: showIntegration ? path : null,
                update: update,
                cleanup: cleanup,
              ),
            )
          else
            applicationGroup(),
        ],
      ),
    );
  }
}
