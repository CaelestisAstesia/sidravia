import "file_locations_dialog.dart";
import "../../platform/paths/file_locations.dart";
import '../../shared/widgets/desktop_layout.dart';

import 'package:sidravia_gui/shared/theme/design_metrics.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:sidravia_gui/features/settings/project_settings.dart';
import 'package:sidravia_gui/shared/widgets/core_restart_dialog.dart';
import 'package:flutter/material.dart';
import 'package:flutter/foundation.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';
import 'package:sidravia_gui/preferences/gui_settings.dart';
import 'package:sidravia_gui/app/navigation/app_destination.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/preferences/gui_preferences.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

import 'package:sidravia_gui/platform/installation/installation_manager.dart';
import 'package:sidravia_gui/platform/update/update_check_process.dart';

import 'integration_settings.dart';
import 'settings_dropdown.dart';
import 'connection_settings.dart';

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
    final appearance = GuiPreferencesScope.maybeOf(context);
    final mode = appearance?.value ?? ThemeMode.system;
    final desktopEnabled =
        appearance != null && (desktopPresence?.enabled ?? false);
    final showIntegration = desktopEnabled || createIntegrationManager != null;
    final preferencesReason = appearance == null ? '设置尚未就绪' : null;
    final trayReason = preferencesReason ?? (kIsWeb ? '浏览器预览不支持托盘' : '托盘当前不可用');
    Widget applicationGroup({
      List<Widget> startupRows = const [],
      bool controlOnly = false,
      Widget? path,
      Widget? update,
      Widget? cleanup,
    }) {
      final desktop = DesktopLayout.active(context);
      final groupGap = SizedBox(height: desktop ? 16 : 24);
      final left = <Widget>[
        ConnectionSettings(
          controller: controller,
          onManage: desktop ? null : () => onNavigate(AppPage.configuration),
        ),
        groupGap,
        const DesignSectionTitle('公告'),
        DesignGroup(
          children: [
            _AnnouncementSelector<GuiAnnouncementFrequency>(
              dropdownKey: const ValueKey('announcement-frequency-selector'),
              label: '公告显示频率',
              value:
                  appearance?.announcementFrequency ??
                  GuiAnnouncementFrequency.dailyFirstConnection,
              options: const [
                (GuiAnnouncementFrequency.everyConnection, '每次连接成功后'),
                (GuiAnnouncementFrequency.dailyFirstConnection, '每日首次连接成功后'),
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
                helper:
                    (appearance?.hiddenAnnouncementBehavior ??
                                GuiHiddenAnnouncementBehavior.notify) ==
                            GuiHiddenAnnouncementBehavior.notify &&
                        appearance?.notificationMode ==
                            GuiNotificationMode.silent
                    ? '系统通知已关闭，可在首页查看公告'
                    : null,
                value:
                    appearance?.hiddenAnnouncementBehavior ??
                    GuiHiddenAnnouncementBehavior.notify,
                options: const [
                  (GuiHiddenAnnouncementBehavior.showImmediately, '直接显示公告'),
                  (
                    GuiHiddenAnnouncementBehavior.notify,
                    notificationClickLabel,
                  ),
                  (GuiHiddenAnnouncementBehavior.onRestore, '恢复窗口后显示'),
                ],
                onChanged: appearance == null
                    ? null
                    : (value) => appearance.hiddenAnnouncementBehavior = value,
              ),
          ],
        ),
        groupGap,
        const DesignSectionTitle('常规'),
        DesignGroup(
          children: [
            DesignRow(
              key: const ValueKey('appearance-row'),
              title: '外观',
              subtitle: preferencesReason,
              trailing: AppearanceSelector(
                value: mode,
                onChanged: appearance == null
                    ? null
                    : (value) => appearance.value = value,
              ),
            ),
            DesignRow(
              title: '配色',
              subtitle: preferencesReason,
              trailing: SettingsDropdown<GuiPalette>(
                title: '选择配色',
                frameKey: const ValueKey('palette-selector'),
                labels: const {
                  GuiPalette.classic: '经典蓝',
                  GuiPalette.graphite: '石墨蓝',
                  GuiPalette.lagoon: '青碧',
                  GuiPalette.iris: '鸢尾紫',
                  GuiPalette.rose: '玫瑰',
                  GuiPalette.amber: '琥珀',
                  GuiPalette.pine: '松绿',
                  GuiPalette.sky: '天青',
                },
                swatch: (palette) =>
                    AppTheme.accent(palette, Theme.of(context).brightness),
                value: appearance?.palette ?? GuiPalette.classic,
                onChanged: appearance == null
                    ? null
                    : (value) => appearance.palette = value,
              ),
            ),
            if (!kIsWeb && defaultTargetPlatform == TargetPlatform.linux)
              DesignRow(
                title: '硬件加速',
                subtitle:
                    preferencesReason ?? '使用 GPU 加速界面渲染。遇到显示异常时可尝试关闭，重启应用后生效。',
                trailing: DesignSwitch(
                  label: '硬件加速',
                  value: appearance?.hardwareAcceleration ?? true,
                  onChanged: appearance == null
                      ? null
                      : (v) => appearance.hardwareAcceleration = v,
                ),
              ),
            if (!DesignMetrics.isTouchPlatform(Theme.of(context).platform))
              DesignRow(
                title: '减少动效',
                subtitle: MediaQuery.disableAnimationsOf(context)
                    ? '已跟随系统开启'
                    : preferencesReason,
                trailing: DesignSwitch(
                  label: '减少动效',
                  value:
                      MediaQuery.disableAnimationsOf(context) ||
                      (appearance?.reduceMotion ?? false),
                  onChanged:
                      appearance == null ||
                          MediaQuery.disableAnimationsOf(context)
                      ? null
                      : (v) => appearance.reduceMotion = v,
                ),
              ),
            DesignRow(
              title: '系统通知',
              subtitle: preferencesReason,
              trailing: SettingsDropdown<GuiNotificationMode>(
                title: '选择通知范围',
                frameKey: const ValueKey('notification-mode-frame'),
                dropdownKey: const ValueKey('notification-mode-selector'),
                value:
                    appearance?.notificationMode ??
                    GuiNotificationMode.abnormal,
                labels: const {
                  GuiNotificationMode.silent: '关闭',
                  GuiNotificationMode.abnormal: '仅重要通知',
                  GuiNotificationMode.all: '全部通知',
                },
                onChanged: appearance == null
                    ? null
                    : (value) => appearance.notificationMode = value,
              ),
            ),
          ],
        ),
      ];
      final right = <Widget>[
        const DesignSectionTitle('启动与窗口'),
        DesignGroup(
          children: [
            ...startupRows,
            if (desktopEnabled && !controlOnly)
              DesignRow(
                title: '打开主界面时启动后台',
                trailing: DesignSwitch(
                  label: '打开主界面时启动后台',
                  value: appearance.startBackend,
                  onChanged: (value) => appearance.startBackend = value,
                ),
              ),
            DesignRow(
              key: const ValueKey('start-hidden-row'),
              title: '启动时隐藏到托盘',
              subtitle: desktopEnabled ? null : trayReason,
              trailing: DesignSwitch(
                key: const ValueKey('start-hidden-switch'),
                label: '启动时隐藏到托盘',
                value: appearance?.startHidden ?? false,
                onChanged: desktopEnabled
                    ? (v) => appearance.startHidden = v
                    : null,
              ),
            ),
            DesignRow(
              title: '关闭主窗口时',
              subtitle: desktopEnabled ? null : trayReason,
              trailing: SettingsDropdown<GuiCloseBehavior>(
                title: '选择关闭主窗口时的操作',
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
        groupGap,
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
                    title: '选择日志级别',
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
              subtitle: '连接状态、会话和日志',
              onTap: () => onNavigate(AppPage.diagnostics),
            ),
            if (desktopEnabled && supportsFileLocations)
              DesignRow(title: "文件位置", onTap: () => showFileLocations(context)),
            ?update,
            ?cleanup,
            ...projectSettingsRows(
              context,
              version: controller.snapshot?.daemon.productVersion ?? '暂不可用',
            ),
          ],
        ),
      ];
      if (!desktop) {
        return DesignPage(
          maxWidth: 720,
          horizontalPadding: 24,
          children: [
            DesignHeader(title: '设置', onBack: onBack),
            ...left,
            groupGap,
            ...right,
          ],
        );
      }
      return DesktopPage(
        title: '设置',
        children: [
          LayoutBuilder(
            builder: (context, box) {
              final scale = MediaQuery.textScalerOf(context).scale(12) / 12;
              final split =
                  box.maxWidth >= 626 * scale.clamp(1.0, double.infinity);
              final width = split
                  ? ((box.maxWidth - 18) / 2 * .44).clamp(
                      152.0,
                      180.0 * scale.clamp(1.0, 1.4),
                    )
                  : (180 * scale).clamp(180.0, 252.0);
              Widget column(List<Widget> children) => Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: children,
              );
              return SettingsColumnWidth(
                width: width,
                child: split
                    ? Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Expanded(child: column(left)),
                          const SizedBox(width: 18),
                          Expanded(child: column(right)),
                        ],
                      )
                    : column([...left, groupGap, ...right]),
              );
            },
          ),
        ],
      );
    }

    return ListenableBuilder(
      listenable: desktopPresence ?? const AlwaysStoppedAnimation(false),
      builder: (context, _) {
        if (showIntegration || (desktopPresence?.supported ?? false)) {
          return IntegrationSettings(
            manager: integrationManager,
            onManagedAction: controller.performManagedServiceAction,
            machineService: controller.machineService,
            onServiceChanged: controller.refreshManagedMode,
            createManager:
                createIntegrationManager ??
                () => createInstallationManager(updateCheck: updateCheck),
            builder: (startupRows, path, update, cleanup, controlOnly) =>
                applicationGroup(
                  controlOnly: controlOnly,
                  startupRows: showIntegration || controlOnly
                      ? startupRows
                      : const [],
                  path: showIntegration ? path : null,
                  update: update,
                  cleanup: cleanup,
                ),
          );
        }
        return applicationGroup();
      },
    );
  }
}
