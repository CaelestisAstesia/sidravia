import 'package:flutter/material.dart';
import 'package:sidravia_gui/platform/installation/data_cleanup.dart';
import 'package:sidravia_gui/platform/integration_failure.dart';
import 'package:sidravia_gui/preferences/gui_preferences.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

class CleanupSettings extends StatefulWidget {
  const CleanupSettings({super.key, required this.manager});

  final DataCleanupManager manager;

  @override
  State<CleanupSettings> createState() => _CleanupSettingsState();
}

class _CleanupSettingsState extends State<CleanupSettings> {
  String? _status;
  bool _busy = false;

  Future<void> _clean() async {
    if (_busy) return;
    final preferences = GuiPreferencesScope.maybeOf(context);
    setState(() => _busy = true);
    try {
      final preview = await widget.manager.previewCleanup();
      if (!mounted || preview == null) return;
      final retained = preview.retained
          .map(
            (category) => switch (category) {
              'shared_announcement_cache' => '共享公告缓存',
              'msi_recovery_records' => '安装恢复记录',
              _ => null,
            },
          )
          .whereType<String>()
          .join('、');
      if (preview.categories.isEmpty) {
        setState(
          () => _status = retained.isEmpty ? '没有待清理的数据' : '已保留$retained',
        );
        return;
      }
      final categories = preview.categories
          .map(
            (category) => switch (category) {
              'configurations_and_credentials' => '连接配置和已保存的密码',
              'gui_settings' => '界面设置',
              'runtime' => '后台运行信息',
              'logs' => '应用日志',
              'update_cache' => '更新缓存',
              _ => category,
            },
          )
          .join('、');
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (dialog) => DesignConfirmationDialog(
          title: const Text('清理本机数据？'),
          content: Text('将停止后台并删除当前账号的$categories。此操作无法撤销。'),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(dialog, false),
              child: const Text('取消'),
            ),
            TextButton(
              onPressed: () => Navigator.pop(dialog, true),
              style: TextButton.styleFrom(
                foregroundColor: Theme.of(dialog).colorScheme.error,
              ),
              child: const Text('删除'),
            ),
          ],
        ),
      );
      if (confirmed != true || !mounted) return;
      Future<void> cleanup() =>
          widget.manager.applyCleanup(preview.confirmation);
      if (preferences == null) {
        await cleanup();
      } else {
        await preferences.clearPersistedData(cleanup);
      }
      if (mounted) {
        final result = retained.isEmpty ? '本机数据已清理' : '本机数据已清理，已保留$retained';
        final warning = preferences?.feedback;
        setState(() => _status = warning == null ? result : '$result。$warning');
      }
    } on IntegrationFailure catch (error) {
      if (mounted) setState(() => _status = error.message);
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    return DesignRow(
      title: '清理本机数据',
      subtitle: _busy ? '正在处理…' : _status,
      onTap: _busy ? null : _clean,
    );
  }
}
