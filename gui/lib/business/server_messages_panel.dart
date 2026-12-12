import 'package:sidravia_gui/shared/widgets/desktop_layout.dart';
import 'package:flutter/material.dart';
import 'package:sidravia_gui/business/business_controller.dart';
import 'package:sidravia_gui/ipc/business_models.dart';
import 'package:sidravia_gui/shared/widgets/design_notice_card.dart';

class ServerMessagesPanel extends StatelessWidget {
  const ServerMessagesPanel({super.key, required this.controller});
  final BusinessController controller;
  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: controller,
    builder: (context, _) {
      final data = controller.snapshot;
      final messages = data?.textSupported == true
          ? data!.messages.reversed.toList()
          : const <ServerTextMessage>[];
      final feedback = data == null || controller.stale && messages.isEmpty
          ? controller.feedback
          : null;
      if (messages.isEmpty && feedback == null) return const SizedBox.shrink();

      final previousMessages =
          messages.isNotEmpty &&
          !data!.statisticsSupported &&
          (controller.stale || !data.current);
      final status = previousMessages
          ? controller.stale
                ? '账户数据未更新 · 显示上次数据'
                : '已停止 · 显示上次数据'
          : null;
      return Padding(
        padding: EdgeInsets.only(top: DesktopLayout.active(context) ? 14 : 10),
        child: DesignNoticeCard(
          key: const ValueKey('home-messages-card'),
          child: messages.isEmpty
              ? Padding(
                  padding: const EdgeInsets.all(10),
                  child: Text(feedback!),
                )
              : _MessageDisclosure(messages: messages, status: status),
        ),
      );
    },
  );
}

class _MessageDisclosure extends StatefulWidget {
  const _MessageDisclosure({required this.messages, this.status});

  final List<ServerTextMessage> messages;
  final String? status;

  @override
  State<_MessageDisclosure> createState() => _MessageDisclosureState();
}

class _MessageDisclosureState extends State<_MessageDisclosure> {
  final _expansion = ExpansibleController();

  @override
  void dispose() {
    _expansion.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final colors = theme.colorScheme;
    final preview = widget.messages.first.text
        .replaceAll(RegExp(r'\s+'), ' ')
        .trim();
    return ExpansionTile(
      controller: _expansion,
      shape: const Border(),
      collapsedShape: const Border(),
      childrenPadding: const EdgeInsets.fromLTRB(10, 0, 10, 8),
      textColor: colors.onSurface,
      collapsedTextColor: colors.onSurface,
      leading: DesktopLayout.active(context)
          ? DesignNoticeCard.leading(context, Icons.forum_outlined)
          : Icon(
              Icons.forum_outlined,
              size: DesignNoticeCard.iconSize,
              color: colors.onSurface,
            ),
      title: const Text('服务器消息'),
      subtitle: Text(
        widget.status ?? preview,
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
        style: theme.textTheme.bodySmall!.copyWith(
          color: colors.onSurfaceVariant,
        ),
      ),
      trailing: ListenableBuilder(
        listenable: _expansion,
        builder: (context, _) => Icon(
          _expansion.isExpanded ? Icons.expand_more : Icons.chevron_right,
          size: DesignNoticeCard.iconSize,
          color: colors.onSurfaceVariant,
        ),
      ),
      children: [
        for (final message in widget.messages) _Message(message: message),
      ],
    );
  }
}

class _Message extends StatelessWidget {
  const _Message({required this.message});
  final ServerTextMessage message;
  @override
  Widget build(BuildContext context) => SizedBox(
    width: double.infinity,
    child: Padding(
      padding: const EdgeInsets.only(bottom: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            message.receivedAt.toLocal().toString().split('.').first,
            style: TextStyle(
              fontSize: 11,
              color: Theme.of(context).colorScheme.onSurfaceVariant,
            ),
          ),
          const SizedBox(height: 4),
          SelectableText(
            message.text,
            style: const TextStyle(fontSize: 12, height: 1.5),
          ),
        ],
      ),
    ),
  );
}
