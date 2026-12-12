import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/features/settings/cleanup_settings.dart';
import 'package:sidravia_gui/platform/installation/data_cleanup.dart';
import 'package:sidravia_gui/platform/integration_failure.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';

class _CleanupManager implements DataCleanupManager {
  bool locked = true;
  final confirmations = <String>[];

  @override
  Future<DataCleanupPreview?> previewCleanup() async =>
      const DataCleanupPreview(
        'fixture-confirmation',
        ['configurations_and_credentials', 'logs'],
        ['shared_announcement_cache'],
      );

  @override
  Future<void> applyCleanup(String confirmation) async {
    confirmations.add(confirmation);
    if (locked) throw const IntegrationFailure('凭据仍待清理');
  }
}

void main() {
  for (final width in [360.0, 960.0]) {
    testWidgets('cleanup confirmation and retry at width $width', (
      tester,
    ) async {
      await tester.binding.setSurfaceSize(Size(width, 720));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final manager = _CleanupManager();
      await tester.pumpWidget(
        MaterialApp(
          theme: width < 600 ? AppTheme.dark() : AppTheme.light(),
          home: Scaffold(body: CleanupSettings(manager: manager)),
        ),
      );
      await tester.pumpAndSettle();

      Future<void> openConfirmation() async {
        await tester.tap(find.text('清理本机数据'));
        await tester.pumpAndSettle();
        expect(find.textContaining('连接配置和已保存的密码、应用日志'), findsOneWidget);
      }

      await openConfirmation();
      await tester.tap(find.text('取消'));
      await tester.pumpAndSettle();
      expect(manager.confirmations, isEmpty);

      await openConfirmation();
      await tester.tap(find.text('删除'));
      await tester.pumpAndSettle();
      expect(find.text('凭据仍待清理'), findsOneWidget);

      manager.locked = false;
      await openConfirmation();
      await tester.tap(find.text('删除'));
      await tester.pumpAndSettle();
      expect(find.text('本机数据已清理，已保留共享公告缓存'), findsOneWidget);
      expect(manager.confirmations, [
        'fixture-confirmation',
        'fixture-confirmation',
      ]);
    });
  }
}
