import 'package:flutter/material.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/connection/state/gui_capabilities.dart';
import 'package:sidravia_gui/features/configuration/connection_configuration_dialog.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';
import 'package:sidravia_gui/shared/widgets/insecure_storage_confirmation.dart';

class ConnectionSettings extends StatelessWidget {
  const ConnectionSettings({
    super.key,
    required this.controller,
    required this.onManage,
  });

  final GuiController controller;
  final VoidCallback? onManage;

  @override
  Widget build(BuildContext context) {
    final caps = controller.capabilities;
    final automation = caps.ordinaryAutomation;
    final selected = caps.selectedConfiguration;
    final name = selected == null ? null : configurationLabel(selected);
    final enabled = caps.canSetOrdinaryAutomation;
    final unavailable = automation == null
        ? caps.settingsDisabledReason ?? '当前后台不支持普通模式自动化设置'
        : '正在处理操作，请稍后修改连接设置';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const DesignSectionTitle('连接'),
        DesignGroup(
          children: [
            if (onManage != null)
              DesignRow(
                title: '连接配置',
                subtitle: switch (caps.capability) {
                  GuiCapabilityState.ambiguousSessions ||
                  GuiCapabilityState.pendingSessionCleanup =>
                    caps.configurationDescription,
                  _ => name ?? (caps.catalogReady ? '尚未选中配置' : unavailable),
                },
                onTap: onManage,
              ),
            DesignRow(
              key: const ValueKey('auto-login-row'),
              title: '启动时自动登录',
              subtitle: automation?.autoLogin == true
                  ? (name == null ? '请先选择连接配置' : '下次启动时使用「$name」')
                  : '后台以普通模式启动时使用所选配置',
              trailing: Tooltip(
                message: enabled ? '启动时自动登录' : unavailable,
                child: DesignSwitch(
                  key: const ValueKey('auto-login-switch'),
                  label: '启动时自动登录',
                  value: automation?.autoLogin ?? false,
                  onChanged: enabled
                      ? (value) => controller.setOrdinaryAutomation(
                          autoLogin: value,
                          onInsecureStorageConfirmation: (operation) =>
                              context.mounted
                              ? confirmInsecureStorage(context, operation)
                              : Future.value(false),
                        )
                      : null,
                ),
              ),
            ),
            DesignRow(
              key: const ValueKey('auto-reconnect-row'),
              title: '自动重连',
              subtitle: '普通连接意外中断后自动重试',
              trailing: Tooltip(
                message: enabled ? '自动重连' : unavailable,
                child: DesignSwitch(
                  key: const ValueKey('auto-reconnect-switch'),
                  label: '自动重连',
                  value: automation?.autoReconnect ?? false,
                  onChanged: enabled
                      ? (value) => controller.setOrdinaryAutomation(
                          autoReconnect: value,
                          onInsecureStorageConfirmation: (operation) =>
                              context.mounted
                              ? confirmInsecureStorage(context, operation)
                              : Future.value(false),
                        )
                      : null,
                ),
              ),
            ),
          ],
        ),
        if (controller.notice case final String notice)
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: DesignHelper(notice),
          ),
      ],
    );
  }
}
