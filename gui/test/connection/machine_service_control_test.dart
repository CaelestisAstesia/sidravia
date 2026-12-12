import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/features/settings/integration_settings.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';
import 'package:sidravia_gui/platform/installation/installation_manager.dart';
import 'package:sidravia_gui/platform/installation/windows_installation_manager.dart';
import 'package:sidravia_gui/platform/integration_failure.dart';

import '../support/installation_manager_fixture.dart';

const directory = r'C:\Program Files\Sidravia';
Map<String, dynamic> receipt(bool running) => {
  'ok': true,
  'code': 'ok',
  if (running) 'daemonPid': 42,
  'userService': {
    'supported': true,
    'registrationKnown': true,
    'registered': true,
    'directory': directory,
    'running': running,
  },
};

class Machine extends FakeManager
    implements UserServiceManager, GuiBootstrapper, GuiManagedBootstrapper {
  bool running = true;
  int observations = 0;
  bool authorized = true;
  final actions = <String>[];
  @override
  Future<IntegrationStatus> status() async => IntegrationStatus(
    pathEnabled: false,
    autostart: 'disabled',
    guiAvailable: true,
    userService: await userService('status'),
  );
  @override
  Future<UserServiceStatus> userService(String action) async {
    if (!authorized) throw const ServiceStatusFailure('无法核验服务身份');
    if (action != 'status') {
      actions.add(action);
      running = action == 'start';
    }
    return decodeMachineService(receipt(running), directory, action);
  }

  @override
  Future<GuiBootstrapResult> bootstrap() => connectManagedBackend();
  @override
  Future<GuiBootstrapResult> connectManagedBackend() async {
    observations++;
    return running
        ? const GuiBootstrapResult.success(
            WindowsServiceBootstrap(
              productVersion: '1.0.0',
              buildId: 'build',
              daemonPid: 42,
              serviceGeneration: 'test',
            ),
          )
        : const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
  }
}

class _Client implements SidraviaIpcClient {
  @override
  Future<DaemonStatus> daemonStatus() async => DaemonStatus(
    productVersion: '1.0.0',
    buildId: 'build',
    pid: 42,
    status: 'running',
    mode: 'windows_service',
  );
  @override
  Future<void> close() async {}
  @override
  dynamic noSuchMethod(Invocation invocation) =>
      throw StateError('Unexpected service operation');
}

void main() {
  testWidgets('denied service cannot fall back to login startup', (
    tester,
  ) async {
    final manager = Machine()..authorized = false;
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(body: IntegrationSettings(manager: manager)),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('无法核验服务身份'), findsOneWidget);
    expect(find.text('自动启动'), findsNothing);
    expect(find.text('启动后台'), findsNothing);
    manager.authorized = true;
    await tester.tap(find.text('重试'));
    await tester.pumpAndSettle();
    expect(find.text('停止后台'), findsOneWidget);
    expect(manager.actions, isEmpty);
  });

  test(
    'service receipt requires exact installation and confirmed transition',
    () {
      for (final value in [
        {'ok': false, 'code': 'service_access_denied'},
        {...receipt(true), 'daemonPid': 0},
        {...receipt(false), 'daemonPid': 42},
        {
          ...receipt(true),
          'userService': {
            ...receipt(true)['userService'] as Map<String, dynamic>,
            'registrationKnown': false,
          },
        },
      ]) {
        expect(
          () => decodeMachineService(value, directory, 'status'),
          throwsA(isA<IntegrationFailure>()),
        );
      }
      expect(
        () => decodeMachineService(receipt(true), 'other', 'status'),
        throwsA(isA<IntegrationFailure>()),
      );
      expect(
        () => decodeMachineService(receipt(false), directory, 'start'),
        throwsA(isA<IntegrationFailure>()),
      );
      expect(
        () => decodeMachineService(receipt(true), directory, 'stop'),
        throwsA(isA<IntegrationFailure>()),
      );
    },
  );
  testWidgets('fixed service stop and start return to read-only status', (
    tester,
  ) async {
    final manager = Machine();
    final controller = GuiController(
      bootstrapper: manager,
      connector: (_) async => _Client(),
      reconnectDelay: const Duration(milliseconds: 50),
    )..bindUserService(manager);
    await controller.start();
    expect(controller.usesSystemdLogs, isFalse);
    expect(await controller.performManagedServiceAction('restart'), isFalse);
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: IntegrationSettings(
            manager: manager,
            onManagedAction: controller.performManagedServiceAction,
            onServiceChanged: controller.refreshManagedMode,
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    for (final label in ['后台管理方式', '注销后保留用户服务', '自动启动', '加入用户 PATH']) {
      expect(find.text(label), findsNothing);
    }
    expect(find.text('上次查询时运行中'), findsOneWidget);
    await tester.tap(find.text('停止后台'));
    await tester.pumpAndSettle();
    expect(manager.actions, isEmpty);
    await tester.tap(find.text('确认'));
    await tester.pumpAndSettle();
    expect(controller.connectionPresentation.statusTitle, '后台已停止');
    final stoppedAt = manager.observations;
    await tester.pump(const Duration(seconds: 35));
    expect(manager.observations, stoppedAt);
    await tester.tap(find.text('启动后台'));
    await tester.pumpAndSettle();
    expect(manager.actions, ['stop', 'start']);
    expect(manager.observations, stoppedAt + 1);
    expect(controller.failure?.code, 'service_status_only');
    expect(controller.snapshot, isNull);
    expect(find.text('上次查询时运行中'), findsOneWidget);
    expect(find.textContaining('操作未完成'), findsNothing);
    await tester.pumpWidget(
      MaterialApp(
        home: IntegrationSettings(manager: manager, advancedOnly: true),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('解除当前安装登记'), findsNothing);
    expect(find.text('重启后台'), findsNothing);
    await controller.close();
  });
}
