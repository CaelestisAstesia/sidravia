import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/app/navigation/app_destination.dart';
import 'package:sidravia_gui/features/home/home_page.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/desktop/tray_popover_contract.dart';
import 'package:sidravia_gui/features/settings/integration_settings.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';
import 'package:sidravia_gui/platform/installation/installation_manager.dart';
import 'package:sidravia_gui/platform/installation/windows_installation_manager.dart';
import 'package:sidravia_gui/platform/integration_failure.dart';
import 'package:sidravia_gui/shared/widgets/design_controls.dart';

import '../support/installation_manager_fixture.dart';

const directory = r'C:\Program Files\Sidravia';
Map<String, dynamic> receipt(bool running) => {
  'ok': true,
  'code': 'ok',
  if (running) 'daemonPid': 42,
  'userService': <String, dynamic>{
    'supported': true,
    'registrationKnown': true,
    'registered': true,
    'directory': directory,
    'running': running,
    'enabled': false,
  },
};

class Machine extends FakeManager
    implements UserServiceManager, GuiBootstrapper, GuiManagedBootstrapper {
  bool running = true;
  int observations = 0;
  int failedObservations = 0;
  bool authorized = true;
  int opens = 0;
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
  Future<GuiBootstrapResult> bootstrap() {
    opens++;
    return connectManagedBackend();
  }

  @override
  Future<GuiBootstrapResult> connectManagedBackend() async {
    observations++;
    if (failedObservations > 0) {
      failedObservations--;
      return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
    }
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
  Future<List<InstitutionProfile>> profileList() async => [];
  @override
  Future<List<ConfigurationSummary>> configurationList() async => [];
  @override
  Future<List<SessionSummary>> sessionList() async => [];
  @override
  Future<void> close() async {}
  @override
  dynamic noSuchMethod(Invocation invocation) =>
      throw StateError('Unexpected service operation');
}

Map<String, dynamic> operatorReceipt(
  String action, {
  bool running = false,
  bool? registered,
}) {
  final value = receipt(running);
  final state = value['userService'] as Map<String, dynamic>;
  state['operatorAction'] = action;
  state['registered'] = registered ?? (action == 'revoke');
  return value;
}

Map<String, dynamic> startupReceipt(bool enabled) {
  final value = enabled ? receipt(false) : operatorReceipt('revoke');
  final state = value['userService'] as Map<String, dynamic>;
  state['startupAction'] = enabled ? 'manual' : 'automatic';
  state['enabled'] = enabled;
  return value;
}

class ApplicationManager extends Machine {
  @override
  Future<UserServiceStatus> userService(String action) async =>
      decodeMachineService(operatorReceipt('install'), directory, action);
}

class OperatorManager extends Machine {
  bool automatic = false;
  bool registered = false;
  bool cancel = false;
  @override
  Future<UserServiceStatus> userService(String action) async {
    if (action != 'status') {
      actions.add(action);
      if (action == 'automatic' || action == 'manual') {
        if (cancel) throw const IntegrationFailure('已取消启动方式变更。');
        automatic = action == 'automatic';
      } else {
        if (cancel) throw const IntegrationFailure('已取消权限变更。');
        registered = action == 'grant';
      }
    }
    return decodeMachineService(
      registered ? startupReceipt(automatic) : operatorReceipt('grant'),
      directory,
      'status',
    );
  }
}

void main() {
  test(
    'system MSI login task receipt does not require an editable user PATH',
    () {
      final state = decodeMachineService(
        operatorReceipt('install'),
        directory,
        'status',
      );
      final response = <String, dynamic>{
        'version': 1,
        'ok': true,
        'code': 'ok',
        'capabilities': ['user_autostart'],
        'pathEnabled': false,
        'guiAvailable': true,
        'autostart': 'gui',
      };
      final status = IntegrationStatus.fromResponse(
        response,
        userService: state,
        serviceChecked: true,
      );
      expect(status.autostart, 'gui');
      expect(status.userPathSupported, isFalse);
      expect(status.userService?.operatorAction, 'install');
      expect(
        () => IntegrationStatus.fromResponse(response),
        throwsA(isA<IntegrationFailure>()),
      );
      expect(
        () => IntegrationStatus.fromResponse({
          ...response,
          'capabilities': ['user_path'],
        }, userService: state),
        throwsA(isA<IntegrationFailure>()),
      );
    },
  );
  test(
    'system MSI defaults to application management until explicit installation',
    () {
      final state = decodeMachineService(
        operatorReceipt('install'),
        directory,
        'status',
      );
      expect(state.controlOnly, isFalse);
      expect(state.canControl, isFalse);
      expect(state.directory, isNull);
      for (final invalid in [
        operatorReceipt('install', registered: true),
        operatorReceipt('install', running: true),
      ]) {
        expect(
          () => decodeMachineService(invalid, directory, 'status'),
          throwsA(isA<ServiceStatusFailure>()),
        );
      }
    },
  );
  test('operator actions require matching stopped registration and explicit status', () {
    for (final value in [
      operatorReceipt('grant', registered: true),
      operatorReceipt('revoke', registered: false),
      operatorReceipt('revoke', running: true),
      operatorReceipt('grant', running: true),
      operatorReceipt('replace', registered: true),
    ]) {
      expect(
        () => decodeMachineService(value, directory, 'status'),
        throwsA(isA<ServiceStatusFailure>()),
      );
    }
    expect(
      () => decodeMachineService(operatorReceipt('revoke'), directory, 'stop'),
      throwsA(isA<ServiceStatusFailure>()),
    );
    expect(
      decodeMachineService(
        operatorReceipt('grant'),
        directory,
        'status',
      ).canControl,
      isFalse,
    );
  });
  test('startup requires a matching stopped, registered status', () {
    for (final invalid in [
      {'startupAction': 'manual'},
      {'startupAction': 'other'},
      {'enabled': true, 'operatorAction': 'revoke'},
      {'running': true},
      {'registered': false, 'operatorAction': 'grant'},
      {'enabled': null},
    ]) {
      final value = startupReceipt(invalid['enabled'] == true);
      (value['userService'] as Map<String, dynamic>).addAll(invalid);
      if (invalid['running'] == true) value['daemonPid'] = 42;
      expect(
        () => decodeMachineService(value, directory, 'status'),
        throwsA(isA<ServiceStatusFailure>()),
      );
    }
    expect(
      () => decodeMachineService(startupReceipt(true), directory, 'stop'),
      throwsA(isA<ServiceStatusFailure>()),
    );
  });
  for (final wide in [true, false]) {
    testWidgets(
      'system installation retains login startup before service opt-in wide=$wide',
      (tester) async {
        tester.view.devicePixelRatio = 1;
        tester.view.physicalSize = Size(wide ? 1000 : 360, 640);
        addTearDown(tester.view.resetPhysicalSize);
        addTearDown(tester.view.resetDevicePixelRatio);
        await tester.pumpWidget(
          MaterialApp(
            theme: wide ? ThemeData.light() : ThemeData.dark(),
            home: Scaffold(
              body: IntegrationSettings(manager: ApplicationManager()),
            ),
          ),
        );
        await tester.pumpAndSettle();
        for (final label in ['启用系统服务', '自动启动', '应用管理']) {
          expect(find.text(label), findsOneWidget);
        }
        for (final label in ['授权管理', '加入用户 PATH', '注销后保留用户服务', '开机自动启动后台']) {
          expect(find.text(label), findsNothing);
        }
      },
    );
  }
  for (final wide in [true, false]) {
    testWidgets(
      'explicit operator approval, cancellation and removal wide=$wide',
      (tester) async {
        tester.view.devicePixelRatio = 1;
        tester.view.physicalSize = Size(wide ? 1000 : 360, 640);
        addTearDown(tester.view.resetPhysicalSize);
        addTearDown(tester.view.resetDevicePixelRatio);
        final manager = OperatorManager();
        await tester.pumpWidget(
          MaterialApp(
            theme: wide ? ThemeData.light() : ThemeData.dark(),
            home: Scaffold(body: IntegrationSettings(manager: manager)),
          ),
        );
        await tester.pumpAndSettle();
        expect(manager.actions, isEmpty);
        expect(find.text('启动后台'), findsNothing);
        expect(find.text('自动启动'), findsNothing);
        final startup = find.byType(DesignSwitch);
        expect(startup, findsNothing);
        manager.cancel = true;
        await tester.tap(find.text('授权管理'));
        await tester.pumpAndSettle();
        expect(find.text('已取消权限变更'), findsOneWidget);
        manager.cancel = false;
        await tester.tap(find.text('授权管理'));
        await tester.pumpAndSettle();
        expect(find.text('启动后台'), findsOneWidget);
        expect(find.text('授权管理'), findsNothing);
        expect(tester.widget<DesignSwitch>(startup).value, isFalse);
        manager.cancel = true;
        await tester.tap(startup);
        await tester.pumpAndSettle();
        expect(find.text('已取消启动方式变更'), findsOneWidget);
        expect(tester.widget<DesignSwitch>(startup).value, isFalse);
        manager.cancel = false;
        await tester.tap(startup);
        await tester.pumpAndSettle();
        expect(tester.widget<DesignSwitch>(startup).value, isTrue);
        expect(find.text('切回应用管理'), findsNothing);
        await tester.tap(startup);
        await tester.pumpAndSettle();
        expect(tester.widget<DesignSwitch>(startup).value, isFalse);
        await tester.tap(find.text('切回应用管理'));
        await tester.pumpAndSettle();
        expect(find.text('启动后台'), findsNothing);
        expect(find.text('授权管理'), findsOneWidget);
        expect(manager.actions, [
          'grant',
          'grant',
          'automatic',
          'automatic',
          'manual',
          'revoke',
        ]);
      },
    );
  }

  testWidgets('pending grant links to settings without changing access', (
    tester,
  ) async {
    final manager = OperatorManager()..running = false;
    final controller = GuiController(
      bootstrapper: manager,
      connector: (_) => fail('unexpected IPC connection'),
    )..bindUserService(manager);
    await controller.start();
    await tester.pump();
    final home = controller.connectionPresentation;
    expect(home.statusTitle, '后台待授权');
    final destinations = <AppPage>[];
    for (final wide in [true, false]) {
      await tester.binding.setSurfaceSize(Size(wide ? 1050 : 390, 780));
      await tester.pumpWidget(
        MaterialApp(
          theme: wide ? ThemeData.light() : ThemeData.dark(),
          home: Scaffold(
            body: HomePage(
              controller: controller,
              onNavigate: destinations.add,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('请在设置中选择「授权管理」'), findsOneWidget);
      await tester.ensureVisible(find.text('设置'));
      await tester.tap(find.text('设置'));
      expect(destinations.removeLast(), AppPage.settings);
    }
    await tester.binding.setSurfaceSize(null);
    expect(home.primaryLabel, '重试连接');
    expect(manager.actions, isEmpty);
    await controller.close();
  });

  for (final failures in [1, 2]) {
    testWidgets(
      'late running receipt resumes one observation after $failures pipe failures',
      (tester) async {
        final manager = Machine()..running = false;
        final controller = GuiController(
          bootstrapper: manager,
          connector: (_) async => _Client(),
          reconnectDelay: const Duration(seconds: 5),
        )..bindUserService(manager);
        await controller.start();
        await tester.pump();
        expect(controller.connectionPresentation.statusTitle, '后台已停止');
        final before = manager.observations;
        manager
          ..running = true
          ..failedObservations = failures;
        await controller.retry();
        await tester.pump();
        expect(manager.observations, before + 2);
        expect(controller.state == GuiConnectionState.ready, failures == 1);
        expect(manager.actions, isEmpty);
        await controller.close();
      },
    );
  }

  testWidgets(
    'external service changes refresh home, settings and tray without starting',
    (tester) async {
      final manager = Machine();
      var connections = 0;
      final controller = GuiController(
        bootstrapper: manager,
        connector: (_) async {
          connections++;
          return _Client();
        },
      )..bindUserService(manager);
      await controller.start();
      await tester.pump();
      final opens = manager.opens;
      TrayPopoverData tray() => TrayPopoverData.fromPresentation(
        controller.connectionPresentation,
        dark: false,
      );
      Future<void> restore() async {
        controller.setPresentationVisible(false);
        controller.setPresentationVisible(true);
        await tester.pumpAndSettle();
      }

      manager.running = false;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ListenableBuilder(
              listenable: controller,
              builder: (_, _) => IntegrationSettings(
                manager: manager,
                machineService: controller.machineService,
                onManagedAction: controller.performManagedServiceAction,
                onServiceChanged: controller.refreshManagedMode,
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('启动后台'), findsOneWidget);
      expect(controller.connectionPresentation.statusTitle, '后台已停止');
      expect(
        tester.widget<DesignSwitch>(find.byType(DesignSwitch)).onChanged,
        isNull,
      );
      expect(tray().primaryLabel, '启动后台');
      final stoppedAt = manager.observations;
      await tester.pump(const Duration(minutes: 1));
      expect(manager.observations, stoppedAt);
      manager.running = true;
      await restore();
      expect(find.text('停止后台'), findsOneWidget);
      expect(
        tester.widget<DesignSwitch>(find.byType(DesignSwitch)).onChanged,
        isNull,
      );
      expect(controller.state, GuiConnectionState.ready);
      expect(connections, 2);
      await restore();
      expect(connections, 2);
      manager.running = false;
      await restore();
      expect(find.text('启动后台'), findsOneWidget);
      expect(tray().statusTitle, '后台已停止');
      manager.authorized = false;
      await restore();
      expect(find.text('启动后台'), findsNothing);
      expect(find.text('自动启动'), findsNothing);
      expect(tray().primaryLabel, isNot('启动后台'));
      expect(manager.actions, isEmpty);
      expect(manager.opens, opens);
      await controller.close();
      expect(connections, 2);
    },
  );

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
  testWidgets('fixed service stop and start restore the business snapshot', (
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
    expect(controller.failure, isNull);
    expect(controller.snapshot?.daemon.mode, 'windows_service');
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
