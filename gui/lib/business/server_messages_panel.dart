import 'package:flutter/material.dart';
import 'package:sidravia_gui/business/business_controller.dart';
import 'package:sidravia_gui/ipc/business_models.dart';

class ServerMessagesPanel extends StatelessWidget {
  const ServerMessagesPanel({
    super.key,
    required this.controller,
    this.followsAnnouncement = false,
  });
  final BusinessController controller;
  final bool followsAnnouncement;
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

      final theme = Theme.of(context);
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (followsAnnouncement && messages.isNotEmpty) ...[
            const SizedBox(height: 10),
            SizedBox(
              key: const ValueKey('home-messages-divider'),
              height: 1,
              child: ColoredBox(color: theme.colorScheme.outlineVariant),
            ),
          ],
          Padding(
            padding: EdgeInsets.fromLTRB(8, messages.isEmpty ? 20 : 24, 8, 0),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (feedback != null) Text(feedback),
                if (messages.isNotEmpty) ...[
                  if (!data!.statisticsSupported &&
                      (controller.stale || !data.current)) ...[
                    Text(
                      controller.stale ? '业务数据暂未更新 · 上次数据' : '已停止 · 上次数据',
                      style: theme.textTheme.bodySmall,
                    ),
                    const SizedBox(height: 8),
                  ],
                  Text('服务器消息', style: theme.textTheme.titleSmall),
                  const SizedBox(height: 8),
                  _Message(message: messages.first),
                  if (messages.length > 1)
                    ExpansionTile(
                      tilePadding: EdgeInsets.zero,
                      childrenPadding: EdgeInsets.zero,
                      title: Text(
                        '查看其余 ${messages.length - 1} 条消息',
                        style: const TextStyle(fontSize: 12),
                      ),
                      children: [
                        for (final message in messages.skip(1))
                          _Message(message: message),
                      ],
                    ),
                ],
              ],
            ),
          ),
        ],
      );
    },
  );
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
