import 'package:flutter/material.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/features/configuration/connection_configuration_dialog.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';
import 'package:sidravia_gui/shared/widgets/insecure_storage_confirmation.dart';

/// The policy target belongs to these settings controls for the current visit.
class ConnectionSettings extends StatefulWidget {
  const ConnectionSettings({
    super.key,
    required this.controller,
    required this.onManage,
    this.onAdd,
  });

  final GuiController controller;
  final VoidCallback onManage;
  final VoidCallback? onAdd;

  @override
  State<ConnectionSettings> createState() => _ConnectionSettingsState();
}

class _ConnectionSettingsState extends State<ConnectionSettings> {
  ({int generation, String id})? _policyTarget;

  @override
  Widget build(BuildContext context) {
    final controller = widget.controller;
    final caps = controller.capabilities;
    final generation = controller.connectionGeneration;
    final configurations = caps.snapshot?.configurations ?? const [];
    final multiple = caps.catalogReady && configurations.length > 1;
    final policyTarget = _policyTarget;
    final c = multiple
        ? (policyTarget?.generation == generation
              ? caps.editableTarget(policyTarget!.id)
              : null)
        : caps.configuration;
    final canEditPolicy = multiple
        ? !caps.busy && controller.supportsOverrideEditing && c?.version != null
        : caps.canEditAutoLogin;
    final connectionReason = shortUiText(
      multiple && c == null && !caps.busy
          ? '请先选择要设置的配置'
          : caps.settingsDisabledReason ?? '请先添加连接配置',
    );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const DesignSectionTitle('连接'),
        DesignGroup(
          children: [
            DesignRow(
              title: '连接配置',
              subtitle: multiple || caps.canEditAutoLogin
                  ? caps.configurationDescription
                  : caps.settingsDisabledReason ??
                        caps.configurationDescription,
              onTap: widget.onManage,
            ),
            if (caps.catalogReady &&
                configurations.isNotEmpty &&
                widget.onAdd != null &&
                controller.supportsOverrideEditing)
              DesignRow(
                title: '添加配置',
                onTap: caps.canCreate ? widget.onAdd : null,
              ),
            if (multiple)
              DesignRow(
                title: '自动登录与重连适用配置',
                subtitle: c == null
                    ? '选择要设置的配置'
                    : '${configurationLabel(c)} · ${configurationIdentity(c)}',
                onTap: caps.busy || !controller.supportsOverrideEditing
                    ? null
                    : () async {
                        final id = await showDesignChoice<String?>(
                          context,
                          title: '选择要设置的配置',
                          value: c?.id,
                          options: [
                            for (final item in configurations)
                              if (caps.editableTarget(item.id) != null)
                                (
                                  item.id,
                                  '${configurationLabel(item)} · ${configurationIdentity(item)}',
                                ),
                          ],
                        );
                        if (id != null &&
                            mounted &&
                            controller.connectionGeneration == generation &&
                            controller.capabilities.editableTarget(id) !=
                                null) {
                          setState(
                            () => _policyTarget = (
                              generation: generation,
                              id: id,
                            ),
                          );
                        }
                      },
              ),
            DesignRow(
              key: const ValueKey('auto-login-row'),
              title: '启动时自动登录',
              subtitle: '启动Sidravia后自动开始认证',
              trailing: Tooltip(
                message: c != null && canEditPolicy
                    ? '启动时自动登录'
                    : connectionReason,
                child: DesignSwitch(
                  key: const ValueKey('auto-login-switch'),
                  label: '启动时自动登录',
                  value: c?.autoLogin ?? false,
                  onChanged: c != null && canEditPolicy
                      ? (value) => controller.setAutoLogin(
                          configurationId: c.id,
                          autoLogin: value,
                          expectedVersion: multiple ? c.version : null,
                          generation: generation,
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
                message: c != null && canEditPolicy ? '自动重连' : connectionReason,
                child: DesignSwitch(
                  key: const ValueKey('auto-reconnect-switch'),
                  label: '自动重连',
                  value: c?.autoReconnect ?? false,
                  onChanged: c != null && canEditPolicy
                      ? (value) => controller.setAutoReconnect(
                          configurationId: c.id,
                          autoReconnect: value,
                          expectedVersion: multiple ? c.version : null,
                          generation: generation,
                          onInsecureStorageConfirmation: (operation) =>
                              confirmInsecureStorage(context, operation),
                        )
                      : null,
                ),
              ),
            ),
          ],
        ),
        if (controller.notice case final String notice when multiple)
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: DesignHelper(notice),
          ),
      ],
    );
  }
}
