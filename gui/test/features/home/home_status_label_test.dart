import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/dev/offline_demo_client.dart';
import 'package:sidravia_gui/features/home/home_page.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';

import '../../support/offline_gui_controller.dart';

void main() {
  for (final width in [320.0, 720.0]) {
    for (final scale in [1.0, 2.0]) {
      for (final dark in [false, true]) {
        testWidgets(
          'status indicator colors, shapes and bounds at $width/$scale dark=$dark',
          (tester) async {
            await tester.binding.setSurfaceSize(Size(width, 900));
            addTearDown(() => tester.binding.setSurfaceSize(null));
            final client = OfflineDemoClient();
            final controller = offlineGuiController(client);
            final theme = dark ? AppTheme.dark() : AppTheme.light();
            final scheme = theme.colorScheme;
            final states = [
              (
                'authenticated',
                '已连接',
                Icons.check_circle_outline_rounded,
                dark ? AppColors.successDark : AppColors.success,
              ),
              (
                'suspended',
                '未连接',
                Icons.circle_outlined,
                scheme.onSurfaceVariant,
              ),
              (
                'authenticating',
                '正在认证',
                Icons.autorenew_rounded,
                scheme.primary,
              ),
              (
                'waiting_for_network',
                '无可用网络',
                Icons.schedule_rounded,
                scheme.tertiary,
              ),
              (
                'waiting_before_retry',
                '等待重试',
                Icons.schedule_rounded,
                scheme.tertiary,
              ),
              (
                'blocked_by_error',
                '认证失败',
                Icons.error_outline_rounded,
                scheme.error,
              ),
              ('empty', '尚未配置', Icons.circle_outlined, scheme.onSurfaceVariant),
              ('stopping', '正在断开', Icons.schedule_rounded, scheme.tertiary),
            ];
            await controller.start();
            await tester.pumpWidget(
              MaterialApp(
                theme: theme,
                builder: (context, child) => MediaQuery(
                  data: MediaQuery.of(context)
                      .copyWith(textScaler: TextScaler.linear(scale)),
                  child: child!,
                ),
                home: HomePage(controller: controller, onNavigate: (_) {}),
              ),
            );
            Rect? first;
            final mark = find.byKey(const ValueKey('home-mark'));
            final status = find.byKey(const ValueKey('home-status'));
            for (final (scenario, title, icon, color) in states) {
              client.selectScenario(scenario);
              await controller.start();
              await tester.pumpAndSettle();
              final label = find.descendant(
                of: mark,
                matching: find.text(title),
              );
              final symbol = find.descendant(
                of: mark,
                matching: find.byIcon(icon),
              );
              expect(label, findsOneWidget, reason: scenario);
              expect(symbol, findsOneWidget, reason: scenario);
              expect(tester.widget<Text>(label).style?.fontSize, 30);
              expect(tester.widget<Text>(label).style?.color, color);
              expect(tester.widget<Icon>(symbol).color, color);
              expect(tester.widget<Icon>(symbol).size, 22 * scale);
              expect(
                find.descendant(of: mark, matching: find.byType(DecoratedBox)),
                findsNothing,
              );
              final bounds = tester.getRect(mark);
              first ??= bounds;
              expect(bounds, first, reason: scenario);
              expect(bounds.center.dx, tester.getCenter(status).dx);
              expect(tester.getCenter(label).dy, tester.getCenter(symbol).dy);
              final group = tester
                  .getRect(symbol)
                  .expandToInclude(tester.getRect(label));
              expect(group.center.dx, closeTo(bounds.center.dx, .01));
              expect(tester.takeException(), isNull);
            }
            await tester.pumpWidget(const SizedBox.shrink());
            await controller.close();
            controller.dispose();
            client.dispose();
          },
        );
      }
    }
  }
}
