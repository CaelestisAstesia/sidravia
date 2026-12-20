import '../../support/runtime_snapshot.dart';

import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/features/diagnostics/connection_diagnostics_page.dart';
import 'package:sidravia_gui/platform/installation/installation_manager.dart';

class _ManagedLogs implements UserServiceManager {
  @override
  Future<UserServiceStatus> userService(String action) async =>
      const UserServiceStatus(
        available: true,
        directory: '/fixture',
        running: true,
        enabled: true,
        linger: false,
        matchesInstallation: true,
        recoveryPending: false,
        canDiscardReplacement: false,
        recoveryBlocked: false,
        canDiscardDamaged: false,
      );
}

void main() {
  testWidgets('systemd diagnostics direct the user to the journal', (
    tester,
  ) async {
    final controller = GuiController(
      bootstrapper: const UnsupportedGuiBootstrapper(),
      connector: (_) => fail('unexpected IPC connection'),
    );
    controller.bindUserService(_ManagedLogs());
    await controller.refreshUserService();
    var opened = false;
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: ConnectionDiagnosticsPage(
            controller: controller,
            onBack: () {},
            onOpenLogDirectory: () async {
              opened = true;
              return true;
            },
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.text('查看后台日志'));
    await tester.pump();
    await tester.tap(find.text('查看后台日志'));
    await tester.pumpAndSettle();
    expect(find.text('journalctl --user -u sidravia.service'), findsOneWidget);
    expect(find.text('打开日志目录'), findsNothing);
    expect(opened, isFalse);
    controller.dispose();
  });

  testWidgets('diagnostics show unavailable facts without inventing values', (
    tester,
  ) async {
    final controller = GuiController(
      bootstrapper: const UnsupportedGuiBootstrapper(),
      connector: (_) => fail('unexpected IPC connection'),
    );
    await tester.pumpWidget(
      MaterialApp(
        home: ConnectionDiagnosticsPage(controller: controller, onBack: () {}),
      ),
    );
    await tester.pump();
    expect(displayedSnapshot(tester)['backend'], isNull);
    expect(displayedSnapshot(tester)['configurations'], isNull);
    expect(find.text('刷新网络诊断'), findsNothing);
    expect(find.text('执行有限 IP 探测'), findsNothing);
    expect(find.byTooltip('复制快照'), findsOneWidget);
    expect(find.text('当前环境不支持重启核心'), findsOneWidget);
    expect(find.text('当前环境无法打开本机目录'), findsOneWidget);
    controller.dispose();
  });

  Future<GuiController> setup(
    WidgetTester tester,
    Future<bool> Function()? open,
  ) async {
    final controller = GuiController(
      bootstrapper: const UnsupportedGuiBootstrapper(),
      connector: (_) => fail('unexpected IPC connection'),
    );
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: ConnectionDiagnosticsPage(
            controller: controller,

            onBack: () {},
            onOpenLogDirectory: open,
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    return controller;
  }

  testWidgets('absent platform callback is honestly disabled', (tester) async {
    final controller = await setup(tester, null);
    try {
      final button = tester.widget<DesignRow>(
        find.widgetWithText(DesignRow, '打开日志目录'),
      );
      expect(button.onTap, isNull);
      expect(find.text('查看本实例的运行日志，便于排查连接问题。'), findsNothing);
      expect(displayedSnapshot(tester)['configurations'], isNull);
      expect(find.text('configuration_count'), findsNothing);
      expect(find.textContaining('探测仅检查指定网络路径'), findsNothing);
    } finally {
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
    }
  });
  testWidgets('busy disables duplicate action; safe failure permits retry', (
    tester,
  ) async {
    final result = Completer<bool>();
    var calls = 0;
    final controller = await setup(tester, () {
      calls++;
      return result.future;
    });
    try {
      await tester.ensureVisible(find.text('打开日志目录'));
      await tester.pump();
      await tester.tap(find.text('打开日志目录'));
      await tester.pump();
      expect(calls, 1);
      expect(
        tester
            .widget<DesignRow>(find.widgetWithText(DesignRow, '正在打开日志目录…'))
            .onTap,
        isNull,
      );
      result.complete(false);
      await tester.pumpAndSettle();
      expect(find.text('无法打开日志目录，请确认目录存在后重试'), findsOneWidget);
      expect(
        tester
            .widget<DesignRow>(find.widgetWithText(DesignRow, '打开日志目录'))
            .onTap,
        isNotNull,
      );
    } finally {
      if (!result.isCompleted) result.complete(false);
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
    }
  });
  for (final throws in [false, true]) {
    testWidgets(
      'success gives no fake file list; errors use fixed message $throws',
      (tester) async {
        final controller = await setup(tester, () async {
          if (throws) throw StateError('secret path');
          return true;
        });
        try {
          await tester.ensureVisible(find.text('打开日志目录'));
          await tester.pump();
          await tester.tap(find.text('打开日志目录'));
          await tester.pumpAndSettle();
          expect(
            find.text('无法打开日志目录，请确认目录存在后重试'),
            throws ? findsOneWidget : findsNothing,
          );
          expect(find.textContaining('secret path'), findsNothing);
          expect(tester.takeException(), isNull);
        } finally {
          await tester.pumpWidget(const SizedBox.shrink());
          await controller.close();
          controller.dispose();
        }
      },
    );
  }
  testWidgets('late completion after unmount does not show feedback', (
    tester,
  ) async {
    final result = Completer<bool>();
    final controller = await setup(tester, () => result.future);
    try {
      await tester.ensureVisible(find.text('打开日志目录'));
      await tester.pump();
      await tester.tap(find.text('打开日志目录'));
      await tester.pump();
      await tester.pumpWidget(const SizedBox.shrink());
      result.complete(false);
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
    } finally {
      if (!result.isCompleted) result.complete(false);
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
    }
  });
}
