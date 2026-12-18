import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/dev/offline_demo_client.dart';
import 'package:sidravia_gui/features/diagnostics/connection_diagnostics_page.dart';
import 'package:sidravia_gui/features/diagnostics/snapshot_code_view.dart';
import 'package:sidravia_gui/features/diagnostics/runtime_snapshot.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart' show BusinessQuery;
import 'package:sidravia_gui/shared/theme/app_theme.dart';

import '../../support/runtime_snapshot.dart';

class SecretBootstrap implements GuiBootstrapper {
  @override
  Future<GuiBootstrapResult> bootstrap() async => GuiBootstrapResult.success(
    GuiBootstrap(
      endpoint: Uri.parse('ws://127.0.0.1:49234/ipc'),
      token: 'private-ipc-bearer-sentinel',
      productVersion: 'test',
      buildId: 'test',
      daemonPid: 7,
      mode: 'desktop',
    ),
  );
}

class SnapshotClient extends OfflineDemoClient {
  @override
  Future<List<SessionSummary>> sessionList() async => [
    SessionSummary(
      id: 'session-original',
      displayName: '原始名称',
      accountName: 'student01@example.edu.cn',
      state: SessionState.authenticated,
      intent: SessionIntent.maintainAuthentication,
      revision: BigInt.parse('18446744073709551615'),
      protocolSocket: NetworkProtocolSocket(
        state: 'open',
        runGeneration: BigInt.parse('9007199254740993'),
        localEndpoint: const NetworkEndpoint('198.51.100.42', 61440),
        remoteEndpoint: const NetworkEndpoint('203.0.113.77', 61440),
      ),
      selectedNetworkBinding: const SessionNetworkBinding(
        interfaceId: '{adapter-raw}',
        displayName: '以太网 · 原名',
        localIpv4Address: '198.51.100.42',
      ),
    ),
  ];
}

class SharedSnapshotFixtureClient extends OfflineDemoClient {
  SharedSnapshotFixtureClient(this.fixture);

  final Map<String, dynamic> fixture;

  @override
  Future<DaemonStatus> daemonStatus() async =>
      decodeDaemonStatus(jsonEncode(fixture['status']));

  @override
  Future<List<ConfigurationSummary>> configurationList() async => [
    for (final page in fixture['configurationPages'] as List)
      ...decodeConfigurationPage(jsonEncode(page)).configurations,
  ];

  @override
  Future<List<SessionSummary>> sessionList() async =>
      decodeSessions((fixture['sessionList'] as String));

  @override
  Future<NetworkInterfacesSnapshot> networkInterfaces() async =>
      decodeNetworkInterfaces(jsonEncode(fixture['network']));
}

class ObservedBusinessClient extends OfflineDemoClient {
  ObservedBusinessClient({required DateTime now}) : super(now: now);

  int queryCount = 0;
  bool rejectQuery = false;

  @override
  BusinessQuery queryBusiness(String sessionId) {
    queryCount++;
    if (rejectQuery) throw const IpcRequestFailure('internal_error');
    return super.queryBusiness(sessionId);
  }
}

void main() {
  test('full diagnostic matches the shared CTL artifact', () async {
    final source = File(
      '../internal/ipc/contract/testdata/v1/diagnostic_snapshot.json',
    ).readAsStringSync();
    final fixture = jsonDecode(source) as Map<String, dynamic>;
    final client = SharedSnapshotFixtureClient(fixture);
    final controller = GuiController(
      bootstrapper: SecretBootstrap(),
      connector: (_) async => client,
    );
    addTearDown(() async {
      await controller.close();
      controller.dispose();
      client.dispose();
    });

    final unavailable =
        jsonDecode(captureRuntimeSnapshot(controller)) as Map<String, dynamic>;
    expect(unavailable['frontend']['snapshotState'], 'unavailable');
    for (final key in ['backend', 'configurations', 'sessions', 'network']) {
      expect(unavailable[key], isNull);
    }

    await controller.start();
    final captured = captureRuntimeSnapshot(
      controller,
      capturedAt: DateTime.utc(2026, 11, 15),
    );
    final actual = jsonDecode(captured) as Map<String, dynamic>;
    expect(actual.remove('capturedAt'), '2026-11-15T00:00:00.000Z');
    expect(actual.remove('frontend')['snapshotState'], 'current');
    expect(actual, fixture['expected']);
    expect(captured, isNot(contains('private-')));
  });

  testWidgets('exports the observed session business totals without querying', (
    tester,
  ) async {
    final now = DateTime.utc(2026, 11, 15, 12);
    final client = ObservedBusinessClient(now: now)
      ..selectScenario('authenticated_business');
    final controller = GuiController(
      bootstrapper: SecretBootstrap(),
      connector: (_) async => client,
      pollDelay: const Duration(days: 1),
    );
    Map<String, dynamic> capture() =>
        jsonDecode(captureRuntimeSnapshot(controller, capturedAt: now))
            as Map<String, dynamic>;

    expect(capture()['frontend']['businessObservation'], isNull);
    await controller.start();
    await tester.pump();
    try {
      final snapshot = capture();
      final session = snapshot['sessions'][0];
      final observedAt = now
          .subtract(const Duration(hours: 2, minutes: 18))
          .toIso8601String();
      expect(snapshot['frontend']['businessObservation'], {
        'sessionId': session['id'],
        'runGeneration': session['protocolSocket']['runGeneration'],
        'revision': session['revision'],
        'current': true,
        'statisticsSupported': true,
        'textSupported': true,
        'updatedAt': observedAt,
        'statistics': {
          'receivedAt': observedAt,
          'trafficBytes': 126418944,
          'balanceCents': 12345,
        },
        'messageCount': 2,
        'lastMessageReceivedAt': observedAt,
      });
      expect(jsonEncode(snapshot), isNot(contains('Offline demo:')));
      expect(client.queryCount, 1);

      // A failed refresh preserves the previous observation as stale.
      client.rejectQuery = true;
      await tester.pump(const Duration(seconds: 5));
      expect(client.queryCount, 2);
      final stale = capture()['frontend']['businessObservation'];
      expect(stale['sessionId'], session['id']);
      expect(stale['statistics']['balanceCents'], 12345);
      expect(stale['current'], isFalse);

      // The shell pauses business polling away from Home. Capturing stays local.
      controller.setBusinessViewVisible(false);
      await tester.pump(const Duration(seconds: 15));
      expect(capture()['frontend']['businessObservation'], stale);
      expect(client.queryCount, 2);
    } finally {
      await controller.close();
      controller.dispose();
      client.dispose();
    }
  });

  testWidgets(
    'snapshot keeps code font and ordinary platform fallbacks',
    (tester) async {
      final theme = AppTheme.light();
      await tester.pumpWidget(
        MaterialApp(
          theme: theme,
          home: const Scaffold(body: SnapshotCodeView(text: '{"state":"已连接"}')),
        ),
      );
      final style = tester
          .widget<SelectableText>(
            find.byKey(const ValueKey('runtime-snapshot-text')),
          )
          .style!;
      expect(style.fontFamily, 'Source Code Pro');
      expect(style.fontFamilyFallback, [
        ?theme.textTheme.bodyMedium!.fontFamily,
        ...?theme.textTheme.bodyMedium!.fontFamilyFallback,
      ]);
    },
    variant: TargetPlatformVariant({
      TargetPlatform.linux,
      TargetPlatform.windows,
    }),
  );

  testWidgets('bundled snapshot font has equal ASCII advances', (tester) async {
    await tester.runAsync(() async {
      final loader = FontLoader('Source Code Pro')
        ..addFont(rootBundle.load('assets/fonts/SourceCodePro-Regular.otf'));
      await loader.load();
    });
    double width(String value) {
      final painter = TextPainter(
        text: TextSpan(
          text: value,
          style: const TextStyle(fontFamily: 'Source Code Pro', fontSize: 12),
        ),
        textDirection: TextDirection.ltr,
      )..layout();
      final valueWidth = painter.width;
      painter.dispose();
      return valueWidth;
    }

    expect(width('iiiiiiii'), closeTo(width('WWWWWWWW'), .001));
    expect(width('01234567'), closeTo(width('abcdefgh'), .001));
  });

  test('snapshot excludes bootstrap secrets and preserves public identities and uint64', () async {
    final client = SnapshotClient();
    final controller = GuiController(
      bootstrapper: SecretBootstrap(),
      connector: (_) async => client,
    );
    await controller.start();
    await client.configurationSetPassword(
      configurationId: 'demo-config',
      password: 'private-password-sentinel',
    );
    final text = captureRuntimeSnapshot(
      controller,
      capturedAt: DateTime.utc(2026, 11, 15),
    );
    final value = jsonDecode(text) as Map<String, dynamic>;
    expect(text, isNot(contains('private-ipc-bearer-sentinel')));
    expect(text, isNot(contains('private-password-sentinel')));
    expect(text, isNot(contains('"password"')));
    expect(text, isNot(contains('"token"')));
    expect(value['sessions'][0]['accountName'], 'student01@example.edu.cn');
    expect(
      value['sessions'][0]['selectedNetworkBinding']['interfaceId'],
      '{adapter-raw}',
    );
    expect(
      value['sessions'][0]['selectedNetworkBinding']['displayName'],
      '以太网 · 原名',
    );
    expect(
      value['sessions'][0]['protocolSocket']['remoteEndpoint']['address'],
      '203.0.113.77',
    );
    expect(value['sessions'][0]['revision'], '18446744073709551615');
    expect(
      value['sessions'][0]['protocolSocket']['runGeneration'],
      '9007199254740993',
    );
    expect(value['configurations'][0]['username'], 'student01');
    expect(
      value['network']['interfaces'][0]['ipv4Assignments'][0]['address'],
      '192.0.2.4',
    );
    expect(value['capturedAt'], '2026-11-15T00:00:00.000Z');
    await controller.close();
    controller.dispose();
    client.dispose();
  });

  testWidgets('snapshot notice matches the frozen capture after a reconnect', (
    tester,
  ) async {
    final client = OfflineDemoClient();
    var reachable = true;
    final controller = GuiController(
      bootstrapper: SecretBootstrap(),
      connector: (_) async {
        if (!reachable) throw const IpcTransportException('ipc_disconnected');
        return client;
      },
      pollDelay: const Duration(days: 1),
    );
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: ConnectionDiagnosticsPage(
            controller: controller,
            websiteLatencyEnabled: false,
            onBack: () {},
          ),
        ),
      ),
    );
    try {
      expect(find.text('后台未连接，暂无快照'), findsOneWidget);
      expect(displayedSnapshot(tester)['backend'], isNull);

      await controller.start();
      await tester.pumpAndSettle();
      expect(find.text('暂无快照，请刷新'), findsOneWidget);
      expect(displayedSnapshot(tester)['backend'], isNull);

      reachable = false;
      await controller.retry();
      await tester.pumpAndSettle();
      expect(find.text('后台未连接，暂无快照'), findsOneWidget);
      expect(displayedSnapshot(tester)['backend'], isNull);

      await tester.ensureVisible(find.byTooltip('刷新快照'));
      await tester.pump();
      await tester.tap(find.byTooltip('刷新快照'));
      await tester.pumpAndSettle();
      expect(find.text('后台未连接 · 显示上次快照'), findsOneWidget);
      final latest = displayedSnapshot(tester);
      expect(latest['backend'], isNotNull);
      expect(latest['frontend']['snapshotState'], 'last_observed');
    } finally {
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
      client.dispose();
    }
  });

  testWidgets(
    'capture stays fixed while backend changes and copy matches display before and after refresh',
    (tester) async {
      String? copied;
      tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
        SystemChannels.platform,
        (call) async {
          if (call.method == 'Clipboard.setData') {
            copied = (call.arguments as Map)['text'] as String;
          }
          return null;
        },
      );
      addTearDown(
        () => tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
          SystemChannels.platform,
          null,
        ),
      );
      final client = OfflineDemoClient();
      final controller = GuiController(
        bootstrapper: SecretBootstrap(),
        connector: (_) async => client,
      );
      await controller.start();
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ConnectionDiagnosticsPage(
              controller: controller,
              onBack: () {},
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      String shown() => displayedSnapshotText(tester);
      final initial = shown();
      await tester.enterText(find.byType(TextField), 'connectionState');
      await tester.pumpAndSettle();
      expect(shown(), initial);
      expect(find.text('1 / 1'), findsOneWidget);
      await tester.pump(const Duration(seconds: 2));
      expect(
        tester.widget<TextField>(find.byType(TextField)).controller!.text,
        'connectionState',
      );
      expect(find.text('1 / 1'), findsOneWidget);
      final codeScroll = tester.widget<SingleChildScrollView>(
        find.descendant(
          of: find.byType(SnapshotCodeView),
          matching: find.byType(SingleChildScrollView),
        ),
      );
      expect(codeScroll.controller!.position.pixels, greaterThan(0));
      await tester.ensureVisible(find.byTooltip('复制快照'));
      await tester.pump();
      await tester.tap(find.byTooltip('复制快照'));
      await tester.pumpAndSettle();
      expect(copied, initial);
      await tester.enterText(find.byType(TextField), 'nonexistent-field');
      await tester.pumpAndSettle();
      expect(find.text('未找到匹配项'), findsOneWidget);
      expect(shown(), initial);
      await tester.ensureVisible(find.byTooltip('清空搜索内容'));
      await tester.pump();
      await tester.tap(find.byTooltip('清空搜索内容'));
      await tester.pumpAndSettle();
      await tester.enterText(find.byType(TextField), 'id');
      await tester.pumpAndSettle();
      expect(
        tester
            .widget<IconButton>(
              find.widgetWithIcon(IconButton, Icons.keyboard_arrow_down),
            )
            .onPressed,
        isNotNull,
      );
      await tester.ensureVisible(find.byTooltip('下一个匹配项'));
      await tester.pump();
      await tester.tap(find.byTooltip('下一个匹配项'));
      await tester.pumpAndSettle();
      expect(find.textContaining('2 /'), findsOneWidget);
      expect(shown(), initial);
      await tester.ensureVisible(find.byTooltip('清空搜索内容'));
      await tester.pump();
      await tester.tap(find.byTooltip('清空搜索内容'));
      await tester.pumpAndSettle();
      client.selectScenario('suspended');
      await controller.retry();
      await tester.pumpAndSettle();
      expect(shown(), initial);
      await tester.ensureVisible(find.byTooltip('复制快照'));
      await tester.pump();
      await tester.tap(find.byTooltip('复制快照'));
      await tester.pumpAndSettle();
      expect(copied, initial);
      await tester.ensureVisible(find.byTooltip('刷新快照'));
      await tester.pump();
      await tester.tap(find.byTooltip('刷新快照'));
      await tester.pump();
      expect(displayedSnapshot(tester)['sessions'][0]['state'], 'suspended');
      expect(shown(), isNot(initial));
      await tester.ensureVisible(find.byTooltip('复制快照'));
      await tester.pump();
      await tester.tap(find.byTooltip('复制快照'));
      await tester.pumpAndSettle();
      expect(copied, shown());
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
      client.dispose();
    },
  );
}
