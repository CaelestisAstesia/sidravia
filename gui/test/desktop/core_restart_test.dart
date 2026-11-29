import 'package:sidravia_gui/features/home/home_page.dart';

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:sidravia_gui/features/settings/settings_page.dart';
import 'package:sidravia_gui/application/preferences/gui_preferences.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/application/gui_controller.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/dev/offline_demo_client.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';

class RestartBootstrap extends OfflineDemoBootstrap
    implements GuiCoreRestarter {
  RestartBootstrap({this.mode = 'desktop'});
  final String mode;

  @override
  Future<GuiBootstrapResult> bootstrap() async => GuiBootstrapResult.success(
    GuiBootstrap(
      endpoint: Uri.parse('ws://offline.invalid/ipc'),
      token: 'offline-only',
      productVersion: 'offline-demo',
      buildId: 'offline-demo',
      daemonPid: 1,
      mode: mode,
    ),
  );

  int calls = 0;
  bool fail = false;
  Completer<void>? wait;
  String? level;
  @override
  Future<GuiBootstrapResult> restartCore(String logLevel) async {
    calls++;
    await wait?.future;
    level = logLevel;
    if (fail) {
      return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
    }
    return bootstrap();
  }
}

class LevelClient extends OfflineDemoClient {
  LevelClient(this.level);
  final String level;
  @override
  Future<DaemonStatus> daemonStatus() async => DaemonStatus(
    productVersion: 'offline-demo',
    buildId: 'offline-demo',
    pid: 1,
    status: 'running',
    mode: 'desktop',
    logLevel: level,
  );
}

void main() {
  testWidgets(
    'dismissed restart notice survives page recreation and next restart is new',
    (tester) async {
      final c = GuiController(
        bootstrapper: RestartBootstrap(),
        connector: (_) async => LevelClient('debug'),
      );
      await c.start();
      await c.restartCore('debug');
      Widget page() => MaterialApp(
        home: AnimatedBuilder(
          animation: c,
          builder: (_, _) => HomePage(controller: c, onNavigate: (_) {}),
        ),
      );
      await tester.pumpWidget(page());
      await tester.pumpAndSettle();
      expect(find.text('核心已重启'), findsOneWidget);
      await tester.tap(find.byTooltip('关闭提示').first);
      await tester.pump();
      expect(c.notice, isNull);
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pumpWidget(page());
      await tester.pumpAndSettle();
      expect(find.text('核心已重启'), findsNothing);
      await c.restartCore('debug');
      await tester.pumpAndSettle();
      expect(find.text('核心已重启'), findsOneWidget);
      await tester.pumpWidget(const SizedBox.shrink());
      await c.close();
      c.dispose();
    },
  );

  test(
    'close during restart awaits operation and prevents late restore',
    () async {
      final old = LevelClient('info');
      final boot = RestartBootstrap()..wait = Completer<void>();
      var connects = 0;
      final c = GuiController(
        bootstrapper: boot,
        connector: (_) async {
          connects++;
          return old;
        },
      );
      await c.start();
      final restart = c.restartCore('debug');
      await Future<void>.delayed(Duration.zero);
      final closing = c.close();
      boot.wait!.complete();
      await closing;
      await restart;
      expect(connects, 1);
      c.dispose();
      old.dispose();
    },
  );

  testWidgets(
    'pending level shows restart left of selector and reverting hides it',
    (tester) async {
      await tester.binding.setSurfaceSize(const Size(960, 1200));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      final client = LevelClient('info');
      final boot = RestartBootstrap();
      final controller = GuiController(
        bootstrapper: boot,
        connector: (_) async => client,
      );
      await controller.start();
      final preferences = GuiPreferences();
      await preferences.initialize();
      preferences.logLevel = 'info';
      await tester.pumpWidget(
        GuiPreferencesScope(
          appearance: preferences,
          child: MaterialApp(
            home: Scaffold(
              body: SettingsPage(
                controller: controller,
                onBack: () {},
                onNavigate: (_) {},
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.widgetWithText(OutlinedButton, '重启核心'), findsNothing);
      preferences.logLevel = 'debug';
      await tester.pumpAndSettle();
      final restart = find.widgetWithText(OutlinedButton, '重启核心');
      expect(restart, findsOneWidget);
      expect(
        tester.getRect(restart).right,
        lessThanOrEqualTo(
          tester.getRect(find.byKey(const ValueKey('log-level-frame'))).left,
        ),
      );
      await tester.ensureVisible(restart);
      await tester.tap(restart);
      await tester.pumpAndSettle();
      await tester.tap(find.text('取消'));
      await tester.pumpAndSettle();
      expect(boot.calls, 0);
      preferences.logLevel = 'info';
      await tester.pumpAndSettle();
      expect(find.widgetWithText(OutlinedButton, '重启核心'), findsNothing);
      await tester.pumpWidget(const SizedBox());
      await controller.close();
      controller.dispose();
      client.dispose();
      preferences.dispose();
    },
  );

  for (final width in [298.0, 360.0, 960.0]) {
    for (final scale in [1.0, 2.0]) {
      testWidgets('pending log controls remain readable $width scale=$scale', (
        tester,
      ) async {
        await tester.binding.setSurfaceSize(Size(width, 1600));
        addTearDown(() => tester.binding.setSurfaceSize(null));
        final client = LevelClient('info');
        final controller = GuiController(
          bootstrapper: RestartBootstrap(),
          connector: (_) async => client,
        );
        await controller.start();
        final preferences = GuiPreferences();
        await preferences.initialize();
        preferences.logLevel = 'debug';
        await tester.pumpWidget(
          GuiPreferencesScope(
            appearance: preferences,
            child: MaterialApp(
              home: MediaQuery(
                data: MediaQueryData(
                  size: Size(width, 1600),
                  textScaler: TextScaler.linear(scale),
                ),
                child: Scaffold(
                  body: SettingsPage(
                    controller: controller,
                    onBack: () {},
                    onNavigate: (_) {},
                  ),
                ),
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();
        await tester.ensureVisible(find.byKey(const ValueKey('log-level-row')));
        await tester.pumpAndSettle();
        final label = tester.getRect(find.text('日志等级'));
        expect(label.height, lessThanOrEqualTo(20 * scale));
        final frame = tester.getRect(
          find.byKey(const ValueKey('log-level-frame')),
        );
        final restart = tester.getRect(
          find.widgetWithText(OutlinedButton, '重启核心'),
        );
        final row = tester.getRect(find.byKey(const ValueKey('log-level-row')));
        expect(frame.right, closeTo(row.right - 12, 1));
        expect(restart.left, greaterThanOrEqualTo(row.left + 12));
        expect(frame.bottom, lessThanOrEqualTo(row.bottom));
        expect(tester.takeException(), isNull);
        await tester.pumpWidget(const SizedBox());
        await controller.close();
        controller.dispose();
        client.dispose();
        await preferences.settled;
        preferences.dispose();
      });
    }
  }

  for (final connected in [true, false]) {
    test('restart restores previous maintain intent $connected', () async {
      final old = LevelClient('info');
      if (!connected) old.selectScenario('suspended');
      final fresh = LevelClient('debug')..selectScenario('suspended');
      final boot = RestartBootstrap();
      var connects = 0;
      final c = GuiController(
        bootstrapper: boot,
        connector: (_) async => connects++ == 0 ? old : fresh,
      );
      await c.start();
      expect(c.runningLogLevel, 'info');
      expect(await c.restartCore('debug'), isTrue);
      expect(boot.calls, 1);
      expect(boot.level, 'debug');
      expect(c.runningLogLevel, 'debug');
      expect(
        fresh.operations
            .where((v) => v == 'session.start_configuration')
            .length,
        connected ? 1 : 0,
      );
      await c.close();
      c.dispose();
      old.dispose();
      fresh.dispose();
    });
  }
  test('managed restart leaves authentication to the service policy', () async {
    final old = LevelClient('info');
    final fresh = LevelClient('debug')..selectScenario('suspended');
    var connects = 0;
    final controller = GuiController(
      bootstrapper: RestartBootstrap(mode: 'systemd'),
      connector: (_) async => connects++ == 0 ? old : fresh,
    );
    await controller.start();
    expect(controller.usesSystemdLogs, isTrue);
    expect(await controller.restartCore('debug'), isTrue);
    expect(controller.runningLogLevel, 'debug');
    expect(fresh.operations, isNot(contains('session.start_configuration')));
    await controller.close();
    controller.dispose();
    old.dispose();
    fresh.dispose();
  });
  test('failed restart does not reconnect or automatically restart', () async {
    final old = LevelClient('info');
    final boot = RestartBootstrap()..fail = true;
    var connects = 0;
    final c = GuiController(
      bootstrapper: boot,
      connector: (_) async {
        connects++;
        return old;
      },
      reconnectDelay: const Duration(milliseconds: 1),
    );
    await c.start();
    expect(await c.restartCore('debug'), isFalse);
    await Future<void>.delayed(const Duration(milliseconds: 30));
    expect(boot.calls, 1);
    expect(connects, 1);
    expect(c.notice, contains('失败'));
    await c.close();
    c.dispose();
    old.dispose();
  });
}
