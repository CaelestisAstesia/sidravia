import '../support/pump_pending.dart';

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/app/sidravia_app.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';
import 'package:sidravia_gui/dev/offline_demo_client.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';

const channel = MethodChannel(desktopPresenceChannelName);

Future<void> requestExit({
  bool maintenance = false,
  bool fromTray = false,
}) async {
  await TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
      .handlePlatformMessage(
        desktopPresenceChannelName,
        const StandardMethodCodec().encodeMethodCall(
          fromTray
              ? const MethodCall('trayAction', {'kind': 'exit'})
              : MethodCall(
                  maintenance ? 'maintenanceExitRequested' : 'exitRequested',
                ),
        ),
        (_) {},
      );
}

class ExitClient extends OfflineDemoClient implements SidraviaDesktopClient {
  ExitClient(this.events, this.mode);
  final List<String> events;
  final String mode;
  bool failStop = false;

  @override
  Future<DaemonStatus> daemonStatus() async => DaemonStatus(
    productVersion: 'offline-demo',
    buildId: 'offline-demo',
    pid: 1,
    status: 'running',
    mode: mode,
    desktopOwnerPid: mode == 'desktop' ? 1 : null,
  );

  @override
  Future<DaemonStopResult> daemonStop() async {
    events.add('stop');
    if (failStop) throw const IpcRequestFailure('internal');
    return const DaemonStopResult(status: 'stopping');
  }
}

class ExitBootstrap implements GuiBootstrapper {
  ExitBootstrap(this.mode);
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
}

Future<(GuiController, ExitClient, DesktopPresence)> mount(
  WidgetTester tester,
  List<String> events, {
  String scenario = 'authenticated',
  String mode = 'desktop',
  bool failBegin = false,
  bool failStop = false,
  bool? visible,
}) async {
  final messenger =
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
  messenger.setMockMethodCallHandler(channel, (call) async {
    if (call.method == 'initialize') return 'primary';
    if (call.method == 'getVisibility') return visible;
    if (call.method == 'beginExit' ||
        call.method == 'cancelExit' ||
        call.method == 'destroy' ||
        call.method == 'restoreMain') {
      events.add(call.method);
    }
    if (call.method == 'beginExit' && failBegin) {
      throw PlatformException(code: 'failed');
    }
    return null;
  });
  final presence = DesktopPresence(channel: channel);
  await presence.initialize();
  final client = ExitClient(events, mode)
    ..selectScenario(scenario)
    ..failStop = failStop;
  final controller = GuiController(
    bootstrapper: ExitBootstrap(mode),
    connector: (_) async => client,
    pollDelay: const Duration(days: 1),
  );
  await controller.start();
  await tester.pumpWidget(
    SidraviaApp(controller: controller, desktopPresence: presence),
  );
  await _pumpExit(tester, scenario);
  addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
  return (controller, client, presence);
}

Future<void> _pumpExit(WidgetTester tester, String? scenario) async {
  if (scenario == 'authenticating') {
    await pumpPending(tester);
  } else {
    await tester.pumpAndSettle();
  }
}

Future<void> cleanup(
  WidgetTester tester,
  GuiController controller,
  ExitClient client,
) async {
  await tester.pumpWidget(const SizedBox());
  await controller.close();
  client.dispose();
}

void main() {
  testWidgets('temporary connection warning precedes maintenance consent', (
    tester,
  ) async {
    final events = <String>[];
    final (controller, client, _) = await mount(tester, events, visible: true);
    const status = MaintenanceStatus(
      '0123456789abcdef0123456789abcdef',
      'requested',
      true,
      interruptedOneShot: 2,
    );
    final cancelled = controller.onMaintenancePrepare!(status);
    await tester.pumpAndSettle();
    expect(find.text('本次更新将断开 2 条临时连接，更新完成后不会恢复。'), findsOneWidget);
    expect(events, isEmpty);
    await tester.tap(find.text('取消'));
    await tester.pumpAndSettle();
    expect(await cancelled, (accepted: false, visible: true));
    final confirmed = controller.onMaintenancePrepare!(status);
    await tester.pumpAndSettle();
    await tester.tap(find.text('确认'));
    await tester.pumpAndSettle();
    expect(await confirmed, (accepted: true, visible: true));
    expect(events, isEmpty);
    await cleanup(tester, controller, client);
  });

  for (final scenario in [
    'authenticated',
    'authenticating',
    'waiting_for_network',
    'waiting_before_retry',
  ]) {
    testWidgets('maintenance disconnects $scenario without confirmation', (
      tester,
    ) async {
      final events = <String>[];
      final (controller, client, _) = await mount(
        tester,
        events,
        scenario: scenario,
      );
      unawaited(requestExit(maintenance: true));
      await _pumpExit(tester, scenario);
      expect(find.text('断开连接并退出？'), findsNothing);
      expect(events, ['beginExit', 'stop', 'destroy']);
      await cleanup(tester, controller, client);
    });
  }
  testWidgets('maintenance preserves unsaved draft without a hidden prompt', (
    tester,
  ) async {
    final events = <String>[];
    final (controller, client, _) = await mount(tester, events);
    await tester.tap(find.byKey(const ValueKey('home-configuration-button')));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(TextField).first, 'unsaved');
    unawaited(requestExit(maintenance: true));
    await tester.pumpAndSettle();
    expect(events, ['cancelExit']);
    expect(find.byType(AlertDialog), findsNothing);
    expect(
      tester.widget<TextField>(find.byType(TextField).first).controller!.text,
      'unsaved',
    );
    await cleanup(tester, controller, client);
  });
  for (final scenario in [
    'authenticated',
    'authenticating',
    'waiting_for_network',
    'waiting_before_retry',
  ]) {
    testWidgets('consent precedes exit timer and stop for $scenario', (
      tester,
    ) async {
      final events = <String>[];
      final (controller, client, _) = await mount(
        tester,
        events,
        scenario: scenario,
      );
      unawaited(requestExit());
      await _pumpExit(tester, scenario);
      expect(find.text('断开连接并退出？'), findsOneWidget);
      await tester.pump(const Duration(seconds: 7));
      expect(events, isEmpty);
      unawaited(requestExit());
      await tester.pump();
      expect(find.byType(AlertDialog), findsOneWidget);
      await tester.tap(find.text('取消'));
      await _pumpExit(tester, scenario);
      expect(events, ['cancelExit']);
      unawaited(requestExit());
      await _pumpExit(tester, scenario);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await _pumpExit(tester, scenario);
      expect(events, ['cancelExit', 'cancelExit']);
      unawaited(requestExit());
      await _pumpExit(tester, scenario);
      await tester.tap(find.text('断开并退出'));
      await _pumpExit(tester, scenario);
      expect(events, [
        'cancelExit',
        'cancelExit',
        'beginExit',
        'stop',
        'destroy',
      ]);
      unawaited(requestExit());
      await tester.pump();
      expect(events.where((e) => e == 'stop'), hasLength(1));
      await cleanup(tester, controller, client);
    });
  }
  for (final visibility in [false, null]) {
    testWidgets(
      'online tray exit with visibility $visibility restores for consent',
      (tester) async {
        final events = <String>[];
        final (controller, client, _) = await mount(
          tester,
          events,
          visible: visibility,
        );
        unawaited(requestExit(fromTray: true));
        await tester.pumpAndSettle();
        expect(events, ['restoreMain']);
        expect(find.text('断开连接并退出？'), findsOneWidget);
        await tester.tap(find.text('取消'));
        await tester.pumpAndSettle();
        expect(events, ['restoreMain', 'cancelExit']);
        expect(find.text('断开连接并退出？'), findsNothing);
        await cleanup(tester, controller, client);
      },
    );
  }
  for (final mode in ['systemd', 'headless']) {
    testWidgets('online tray exit leaves the $mode backend running', (
      tester,
    ) async {
      final events = <String>[];
      final (controller, client, _) = await mount(
        tester,
        events,
        mode: mode,
        visible: false,
      );
      expect(
        controller.snapshot?.sessions.single.state,
        SessionState.authenticated,
      );

      unawaited(requestExit(fromTray: true));
      await tester.pumpAndSettle();

      expect(find.text('断开连接并退出？'), findsNothing);
      expect(events, ['beginExit', 'destroy']);
      await cleanup(tester, controller, client);
    });
  }
  testWidgets(
    'dirty hidden tray exit restores once before both confirmations',
    (tester) async {
      final events = <String>[];
      final (controller, client, _) = await mount(
        tester,
        events,
        visible: false,
      );
      await tester.tap(find.byKey(const ValueKey('home-configuration-button')));
      await tester.pumpAndSettle();
      await tester.enterText(find.byType(TextField).first, 'unsaved');
      unawaited(requestExit(fromTray: true));
      await tester.pumpAndSettle();
      expect(events, ['restoreMain']);
      await tester.tap(
        find.descendant(
          of: find.byType(AlertDialog),
          matching: find.text('放弃修改'),
        ),
      );
      await tester.pumpAndSettle();
      expect(events, ['restoreMain']);
      expect(find.text('断开连接并退出？'), findsOneWidget);
      await tester.tap(find.text('取消'));
      await tester.pumpAndSettle();
      expect(events, ['restoreMain', 'cancelExit']);
      expect(
        tester.widget<TextField>(find.byType(TextField).first).controller!.text,
        'unsaved',
      );
      expect(client.operations, isNot(contains('configuration.update')));
      await cleanup(tester, controller, client);
    },
  );
  for (final failure in ['stop', 'begin']) {
    testWidgets('$failure failure keeps consent boundaries', (tester) async {
      final events = <String>[];
      final (controller, client, _) = await mount(
        tester,
        events,
        failStop: failure == 'stop',
        failBegin: failure == 'begin',
      );
      unawaited(requestExit());
      await tester.pumpAndSettle();
      await tester.tap(find.text('断开并退出'));
      await tester.pumpAndSettle();
      if (failure == 'stop') {
        expect(events, ['beginExit', 'stop', 'destroy']);
      } else {
        expect(events, ['beginExit', 'cancelExit']);
        expect(find.text('暂时无法退出，连接保持不变，请重试。'), findsOneWidget);
      }
      await cleanup(tester, controller, client);
    });
  }
  testWidgets('disconnected exits directly after native acceptance', (
    tester,
  ) async {
    final events = <String>[];
    final (controller, client, _) = await mount(
      tester,
      events,
      scenario: 'suspended',
    );
    unawaited(requestExit());
    await tester.pumpAndSettle();
    expect(find.byType(AlertDialog), findsNothing);
    expect(events, ['beginExit', 'stop', 'destroy']);
    await cleanup(tester, controller, client);
  });
  testWidgets(
    'dirty exit prompt does not clear draft when either consent cancels',
    (tester) async {
      final events = <String>[];
      final (controller, client, _) = await mount(tester, events);
      await tester.tap(find.byKey(const ValueKey('home-configuration-button')));
      await tester.pumpAndSettle();
      await tester.enterText(find.byType(TextField).first, 'changed');
      unawaited(requestExit());
      await tester.pumpAndSettle();
      await tester.tap(find.text('继续编辑'));
      await tester.pumpAndSettle();
      expect(events, ['cancelExit']);
      unawaited(requestExit());
      await tester.pumpAndSettle();
      await tester.tap(
        find.descendant(
          of: find.byType(AlertDialog),
          matching: find.text('放弃修改'),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('断开连接并退出？'), findsOneWidget);
      await tester.tap(
        find.descendant(
          of: find.byType(AlertDialog),
          matching: find.text('取消'),
        ),
      );
      await tester.pumpAndSettle();
      expect(events, ['cancelExit', 'cancelExit']);
      expect(
        tester.widget<TextField>(find.byType(TextField).first).controller!.text,
        'changed',
      );
      expect(client.operations, isNot(contains('configuration.update')));
      await cleanup(tester, controller, client);
    },
  );
}
