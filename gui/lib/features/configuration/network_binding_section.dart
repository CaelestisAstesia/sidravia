import 'package:flutter/material.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/connection/operations/gui_network_binding.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

/// A controlled editor: the configuration page owns the complete draft.
class NetworkBindingSection extends StatelessWidget {
  const NetworkBindingSection({
    super.key,
    required this.controller,
    required this.policy,
    required this.onChanged,
  });

  final GuiController controller;
  final NetworkBindingPolicy policy;
  final ValueChanged<NetworkBindingPolicy>? onChanged;

  @override
  Widget build(BuildContext context) {
    final choices = networkBindingChoices(controller.snapshot?.network);
    final available =
        policy.interfaceId == null ||
        choices.any((choice) => choice.policy == policy);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        DesignChoiceRow(
          title: '网卡',
          value: policy,
          hint: available ? null : policy.summary,
          options: [
            const DesignChoiceOption(
              NetworkBindingPolicy.automatic(),
              '自动选择网卡',
            ),
            for (final choice in choices)
              DesignChoiceOption(choice.policy, choice.label),
            if (!available)
              DesignChoiceOption(
                policy,
                '指定绑定已不可用：${policy.interfaceId} · ${policy.localIpv4Address}',
                subtitle: '已不可用，不会自动回退',
                enabled: false,
              ),
          ],
          onChanged: onChanged,
        ),
        if (!available)
          const Padding(
            padding: EdgeInsets.fromLTRB(
              DesignMetrics.formInset,
              0,
              DesignMetrics.formInset,
              12,
            ),
            child: DesignHelper('所选网卡或 IPv4 地址已不可用，系统不会自动切换。请重新选择。'),
          ),
      ],
    );
  }
}
