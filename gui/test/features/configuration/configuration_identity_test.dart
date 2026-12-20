import '../../support/configuration_editing.dart';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/dev/offline_demo_client.dart';
import 'package:sidravia_gui/features/configuration/configuration_page.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';

import '../../support/connection_state_fixture.dart'
    show configuration, otherConfiguration, session;

class ReplacementClient extends OfflineDemoClient {
  List<ConfigurationSummary> configurations = [configuration];
  List<SessionSummary> sessions = [];
  bool disconnected = false;
  String daemonState = 'running';
  @override
  Future<DaemonStatus> daemonStatus() async {
    if (disconnected) throw const IpcTransportException('ipc_disconnected');
    return DaemonStatus(
      productVersion: 'test',
      buildId: 'test',
      pid: 1,
      status: daemonState,
      mode: 'desktop',
    );
  }

  final updatedIds = <String>[];
  @override
  Future<List<ConfigurationSummary>> configurationList() async =>
      configurations;
  @override
  Future<List<SessionSummary>> sessionList() async => sessions;
  @override
  Future<ConfigurationSummary> configurationUpdate({
    required String configurationId,
    required String institutionProfileId,
    required String username,
    String? password,
    NetworkBindingPolicy? networkBindingPolicy,
    bool allowInsecureStorage = false,
  }) async {
    updatedIds.add(configurationId);
    return super.configurationUpdate(
      configurationId: configurationId,
      institutionProfileId: institutionProfileId,
      username: username,
      password: password,
      networkBindingPolicy: networkBindingPolicy,
      allowInsecureStorage: allowInsecureStorage,
    );
  }
}

void main() {
  testWidgets('explicit binding is read-only and wraps at 320 scale 2', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(320, 568);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.resetPhysicalSize);
    addTearDown(tester.view.resetDevicePixelRatio);
    final client = OfflineDemoClient()..selectScenario('empty');
    final policy = NetworkBindingPolicy.explicit(
      'loopback-interface-with-a-long-observed-id',
      '127.0.0.1',
    );
    await client.configurationCreate(
      networkBindingPolicy: policy,
      institutionProfileId: 'jlu-521d',
      username: 'u',
      password: 'p',
      autoLogin: false,
      autoReconnect: true,
      allowInsecureStorage: false,
    );
    final controller = GuiController(
      bootstrapper: OfflineDemoBootstrap(),
      connector: (_) async => client,
      pollDelay: const Duration(days: 1),
    );
    await controller.start();
    await tester.pumpWidget(
      MaterialApp(
        builder: (context, child) => MediaQuery(
          data: MediaQuery.of(context)
              .copyWith(textScaler: const TextScaler.linear(2)),
          child: child!,
        ),
        home: Scaffold(
          body: ConfigurationPage(controller: controller, onBack: () {}),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text(policy.summary), findsOneWidget);
    await openPasswordEditor(tester);
    expect(find.byType(TextField), findsNWidgets(2));
    expect(tester.takeException(), isNull);
    await tester.pumpWidget(const SizedBox.shrink());
    controller.dispose();
    client.dispose();
  });

  for (final lifecycle in [
    'bootstrapping',
    'failed',
    'stale',
    'daemonUnavailable',
  ]) {
    testWidgets('$lifecycle never claims first connection', (tester) async {
      final client = ReplacementClient()..configurations = [];
      final controller = GuiController(
        bootstrapper: OfflineDemoBootstrap(),
        connector: (_) async => client,
        pollDelay: const Duration(days: 1),
      );
      if (lifecycle == 'failed') client.disconnected = true;
      if (lifecycle == 'daemonUnavailable') client.daemonState = 'stopped';
      if (lifecycle != 'bootstrapping') await controller.start();
      if (lifecycle == 'stale') {
        client.disconnected = true;
        await controller.retry();
      }
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ConfigurationPage(controller: controller, onBack: () {}),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('首次连接需要机构、账号和密码。'), findsNothing);
      expect(find.byType(TextField), findsNothing);
      expect(find.text('保存修改'), findsNothing);
      expect(
        find.textContaining(
          lifecycle == 'daemonUnavailable' ? '后台服务未运行' : '暂时无法与后台通信',
        ),
        findsOneWidget,
      );
      expect(client.operations, isEmpty);
      await tester.pumpWidget(const SizedBox.shrink());
      controller.dispose();
      client.dispose();
    });
  }
  for (final multiple in [true, false]) {
    testWidgets(
      'unavailable topology never presents a create form multiple=$multiple',
      (tester) async {
        final client = ReplacementClient();
        if (multiple) {
          client.configurations = [configuration, otherConfiguration];
        } else {
          client.sessions = [
            session(SessionState.authenticated, configurationId: 'foreign'),
          ];
        }
        final controller = GuiController(
          bootstrapper: OfflineDemoBootstrap(),
          connector: (_) async => client,
          pollDelay: const Duration(days: 1),
        );
        await controller.start();
        await tester.pumpWidget(
          MaterialApp(
            home: Scaffold(
              body: ConfigurationPage(controller: controller, onBack: () {}),
            ),
          ),
        );
        await tester.pumpAndSettle();
        expect(find.text('首次连接需要机构、账号和密码。'), findsNothing);
        expect(find.byType(TextField), findsNothing);
        expect(find.text('保存修改'), findsNothing);
        expect(
          find.textContaining(multiple ? '选择要编辑的配置' : '无法确定配置与会话的对应关系'),
          findsOneWidget,
        );
        expect(client.operations, isEmpty);
        expect(client.updatedIds, isEmpty);
        await tester.pumpWidget(const SizedBox.shrink());
        controller.dispose();
        client.dispose();
      },
    );
  }
  for (final creating in [false, true]) {
    testWidgets(
      'draft target replacement never writes to new ID creating=$creating',
      (tester) async {
        final client = ReplacementClient();
        if (creating) client.configurations = [];
        final controller = GuiController(
          bootstrapper: OfflineDemoBootstrap(),
          connector: (_) async => client,
          pollDelay: const Duration(milliseconds: 50),
        );
        await controller.start();
        await tester.pumpWidget(
          MaterialApp(
            home: Scaffold(
              body: ConfigurationPage(controller: controller, onBack: () {}),
            ),
          ),
        );
        await tester.pumpAndSettle();
        await tester.enterText(find.byType(TextField).first, 'draft-for-A');
        await openPasswordEditor(tester);
        await tester.enterText(find.byType(TextField).last, 'transient-draft');
        client.configurations = [otherConfiguration];
        await tester.pump(const Duration(milliseconds: 60));
        await tester.pumpAndSettle();
        expect(
          tester
              .widget<TextField>(find.byType(TextField).first)
              .controller!
              .text,
          'draft-for-A',
        );
        expect(
          tester
              .widget<TextField>(find.byType(TextField).last)
              .controller!
              .text,
          'transient-draft',
        );
        expect(find.textContaining('请重新打开后继续编辑'), findsOneWidget);
        final button = find.widgetWithText(
          FilledButton,
          creating ? '保存修改' : '保存修改',
        );
        expect(tester.widget<FilledButton>(button).onPressed, isNull);
        await tester.tap(button);
        await tester.pumpAndSettle();
        expect(client.updatedIds, isEmpty);
        expect(client.operations, isEmpty);
        await tester.pumpWidget(const SizedBox.shrink());
        controller.dispose();
        client.dispose();
      },
    );
  }
}
