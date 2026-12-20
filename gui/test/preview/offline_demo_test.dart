import 'package:sidravia_gui/features/settings/license_browser.dart';

import '../support/announcement_shell_fixture.dart' as school_dispatch;

import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:sidravia_gui/features/configuration/configuration_catalog_page.dart';
import 'package:sidravia_gui/window/sidravia_window_frame.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/dev/interactive_demo_main.dart';
import 'package:sidravia_gui/dev/offline_demo_client.dart';
import 'package:sidravia_gui/features/diagnostics/connection_diagnostics_page.dart';
import 'package:sidravia_gui/features/configuration/configuration_page.dart';
import 'package:sidravia_gui/features/home/home_page.dart';
import 'package:sidravia_gui/features/settings/settings_page.dart';
import 'package:sidravia_gui/app/sidravia_shell.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:sidravia_gui/shared/widgets/design_form_row.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

import '../support/offline_gui_controller.dart';

void main() {
  testWidgets('server message preview keeps the statistics when empty', (
    tester,
  ) async {
    await tester.pumpWidget(const OfflineDemoApp());
    await tester.pumpAndSettle();

    Future<void> choose(String label) async {
      await tester.tap(find.byTooltip('演示场景'));
      await tester.pumpAndSettle();
      await tester.tap(find.text(label));
      await tester.pumpAndSettle();
    }

    await choose('已连接 · 账户业务');
    expect(find.text('服务器消息'), findsOneWidget);
    expect(find.text('已连接'), findsOneWidget);
    expect(find.textContaining('认证成功'), findsNothing);
    expect(find.text('连接时间'), findsOneWidget);
    expect(find.text('连接时长'), findsOneWidget);
    expect(find.byType(ExpansionTile), findsOneWidget);
    await choose('已连接 · 一条服务器消息');
    expect(find.text('服务器消息'), findsOneWidget);
    expect(find.byType(ExpansionTile), findsOneWidget);
    await choose('已连接 · 无服务器消息');
    expect(find.text('服务器消息'), findsNothing);
    expect(find.text('暂无消息'), findsNothing);
    expect(find.byKey(const ValueKey('home-messages-card')), findsNothing);
    expect(find.text('余额'), findsOneWidget);
    expect(find.text('历史计费流量'), findsOneWidget);
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('startup notices use the real removable home pill', (
    tester,
  ) async {
    const legacy = '旧版中有多份配置启用了自动登录。请选择一份配置，再开启自动登录';
    const multi = '多会话模式正在运行，请使用命令行（sidraviactl）管理';
    await tester.pumpWidget(const OfflineDemoApp());
    await tester.pumpAndSettle();

    Future<void> chooseScenario(String label) async {
      await tester.tap(find.byTooltip('演示场景'));
      await tester.pumpAndSettle();
      await tester.tap(find.text(label));
      await tester.pumpAndSettle();
    }

    expect(find.text(legacy), findsNothing);
    await chooseScenario('旧版自动登录冲突');
    expect(find.text(legacy), findsOneWidget);
    await tester.tap(find.byTooltip('关闭提示'));
    await tester.pumpAndSettle();
    expect(find.text(legacy), findsNothing);
    await chooseScenario('旧版自动登录冲突');
    expect(find.text(legacy), findsNothing);

    await chooseScenario('多会话后台');
    expect(find.text(multi), findsOneWidget);
    expect(find.text(legacy), findsNothing);
    await tester.tap(find.byTooltip('关闭提示'));
    await tester.pumpAndSettle();
    expect(find.text(multi), findsNothing);

    await chooseScenario('多配置 · 未连接');
    expect(find.text(legacy), findsNothing);
    await chooseScenario('旧版自动登录冲突');
    expect(find.text(legacy), findsOneWidget);
    await tester.tap(find.byTooltip('设置'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('auto-login-switch')));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('返回'));
    await tester.pumpAndSettle();
    expect(find.text(legacy), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('repair a missing saved password through the existing editor', (
    tester,
  ) async {
    const missing = '找不到此配置的已保存密码，请编辑配置并重新输入密码';
    const locked = '系统密钥环已锁定，请解锁后重试';
    await tester.pumpWidget(const OfflineDemoApp());
    await tester.pumpAndSettle();

    Future<void> tap(Finder target) async {
      await tester.tap(target);
      await tester.pumpAndSettle();
    }

    await tap(find.byTooltip('演示场景'));
    await tap(find.text('系统密钥环锁定'));
    expect(find.text(locked), findsOneWidget);
    expect(find.text(missing), findsNothing);
    await tap(find.text('开始连接'));
    expect(find.text(locked), findsOneWidget);

    await tap(find.byTooltip('演示场景'));
    await tap(find.text('已保存密码缺失'));
    expect(find.text(missing), findsOneWidget);
    await tap(find.text('开始连接'));
    expect(find.text(missing), findsOneWidget);
    await tap(find.text('更改配置'));
    expect(find.text('student01'), findsOneWidget);
    await tap(find.text('更改'));
    final passwordField = find.descendant(
      of: find.byWidgetPredicate(
        (widget) => widget is DesignInputRow && widget.label == '密码',
      ),
      matching: find.byType(TextField),
    );
    await tester.enterText(passwordField, 'replacement-demo');
    await tester.pump();
    await tap(find.text('保存修改'));
    await tap(find.widgetWithText(TextButton, '保存'));
    expect(find.text(missing), findsNothing);
    await tap(find.text('开始连接'));
    expect(find.text('已连接'), findsOneWidget);
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('offline preview connects a selected configuration', (
    tester,
  ) async {
    await tester.pumpWidget(const OfflineDemoApp());
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('演示场景'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('多配置 · 未连接'));
    await tester.pumpAndSettle();
    expect(find.text('连接配置'), findsOneWidget);
    expect(find.text('选择用于本次连接的配置'), findsOneWidget);
    await tester.tap(find.text('选择配置'));
    await tester.pumpAndSettle();
    expect(find.text('选择配置'), findsWidgets);
    await tester.tap(find.text('实验室有线'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('连接').last);
    await tester.pumpAndSettle();
    expect(find.text('断开连接'), findsOneWidget);
    expect(find.textContaining('student02'), findsWidgets);
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('large text at 320 keeps each catalog action within its row', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(320, 800));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final client = OfflineCatalogDemoClient()
      ..selectScenario('multiple_configurations');
    final controller = offlineGuiController(client);
    await controller.start();
    String? edited;
    await tester.pumpWidget(
      MaterialApp(
        theme: AppTheme.dark(),
        builder: (context, child) => MediaQuery(
          data: MediaQuery.of(context)
              .copyWith(textScaler: TextScaler.linear(2)),
          child: child!,
        ),
        home: Scaffold(
          body: ConfigurationCatalogPage(
            controller: controller,
            onBack: () {},
            onAdd: () {},
            onEdit: (id) => edited = id,
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    final row = find.byKey(const ValueKey('configuration-demo-lab'));
    final edit = find.descendant(of: row, matching: find.text('编辑'));
    final delete = find.descendant(of: row, matching: find.text('删除'));
    final identity = find.text('吉林大学 · student02 · demo-lab');
    for (final node in [identity, edit, delete]) {
      final bounds = tester.getRect(node);
      final rowBounds = tester.getRect(row);
      expect(bounds.left, greaterThanOrEqualTo(rowBounds.left));
      expect(bounds.right, lessThanOrEqualTo(rowBounds.right));
    }
    expect(
      tester.getRect(edit).top,
      greaterThan(tester.getRect(identity).bottom),
    );
    expect(tester.getRect(edit).right, lessThan(tester.getRect(delete).left));
    expect(edit.hitTestable(), findsOneWidget);
    expect(delete.hitTestable(), findsOneWidget);
    await tester.tap(edit);
    await tester.pumpAndSettle();
    expect(edited, 'demo-lab');
    expect(controller.capabilities.selectedConfiguration?.id, 'demo-config');
    expect(tester.takeException(), isNull);
    await tester.pumpWidget(const SizedBox.shrink());
    await controller.close();
  });

  for (final size in [const Size(320, 560), const Size(960, 700)]) {
    testWidgets('catalog, keyboard and global switches at ${size.width}', (
      tester,
    ) async {
      await tester.binding.setSurfaceSize(size);
      addTearDown(() => tester.binding.setSurfaceSize(null));

      Future<void> tabTo(Finder target) async {
        for (var index = 0; index < 20; index++) {
          if (Focus.of(tester.element(target)).hasPrimaryFocus) return;
          await tester.sendKeyEvent(LogicalKeyboardKey.tab);
          await tester.pumpAndSettle();
        }
        expect(
          Focus.of(tester.element(target)).hasPrimaryFocus,
          isTrue,
          reason: 'Tab traversal must reach $target',
        );
      }

      Future<void> activateSwitch(String key) async {
        await tabTo(
          find
              .descendant(
                of: find.byKey(ValueKey(key)),
                matching: find.byType(Opacity),
              )
              .first,
        );
        await tester.sendKeyEvent(LogicalKeyboardKey.space);
        await tester.pumpAndSettle();
      }

      final client = OfflineCatalogDemoClient()
        ..selectScenario('multiple_configurations');
      final controller = offlineGuiController(client);
      await controller.start();
      expect(
        await controller.connectSelectedConfiguration(
          controller.snapshot!.configurations.first,
          generation: controller.connectionGeneration,
        ),
        isTrue,
      );
      final session = controller.snapshot!.sessions.single.id;
      await tester.pumpWidget(
        MaterialApp(
          theme: size.width < 400 ? AppTheme.light() : AppTheme.dark(),
          home: SidraviaShell(controller: controller),
        ),
      );
      await tester.pumpAndSettle();

      await tester.tap(find.byTooltip('设置'));
      await tester.pumpAndSettle();
      await activateSwitch('auto-login-switch');
      expect(controller.capabilities.ordinaryAutomation!.autoLogin, isTrue);
      await tester.tap(find.text('连接配置'));
      await tester.pumpAndSettle();
      expect(find.byTooltip('添加配置').hitTestable(), findsOneWidget);
      expect(find.byIcon(Icons.radio_button_checked), findsOneWidget);

      await tabTo(
        find.descendant(
          of: find.byTooltip('添加配置'),
          matching: find.byIcon(Icons.add),
        ),
      );
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(find.byType(ConfigurationPage), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      expect(find.byType(ConfigurationCatalogPage), findsOneWidget);

      final labName = find.text('实验室有线');
      await tabTo(labName);
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(controller.capabilities.selectedConfiguration?.id, 'demo-lab');
      expect(controller.snapshot!.sessions.single.id, session);
      expect(
        controller.snapshot!.sessions.single.configurationId,
        'demo-config',
      );

      await tester.tap(find.text('吉林大学'));
      await tester.pumpAndSettle();
      expect(controller.capabilities.selectedConfiguration?.id, 'demo-config');
      expect(find.text('编辑'), findsNWidgets(2));
      expect(find.text('删除'), findsNWidgets(2));
      await tabTo(
        find.descendant(
          of: find.byTooltip('编辑 实验室有线'),
          matching: find.text('编辑'),
        ),
      );
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(find.byType(ConfigurationPage), findsOneWidget);
      expect(find.text('student02'), findsOneWidget);
      expect(controller.capabilities.selectedConfiguration?.id, 'demo-config');
      await tester.enterText(
        find.descendant(
          of: find.widgetWithText(DesignInputRow, '配置名称'),
          matching: find.byType(TextField),
        ),
        '实验室备用',
      );
      await tester.pumpAndSettle();
      final save = find.text('保存修改');
      await tester.ensureVisible(save);
      await tester.pumpAndSettle();
      await tester.tap(save);
      await tester.pumpAndSettle();
      await tester.tap(find.text('保存'));
      await tester.pumpAndSettle();
      expect(find.byType(ConfigurationCatalogPage), findsOneWidget);
      expect(find.text('实验室备用'), findsOneWidget);
      expect(controller.snapshot!.sessions.single.id, session);

      final edit = find.descendant(
        of: find.byTooltip('编辑 实验室备用'),
        matching: find.text('编辑'),
      );
      final delete = find.descendant(
        of: find.byTooltip('删除 实验室备用'),
        matching: find.text('删除'),
      );
      expect(edit.hitTestable(), findsOneWidget);
      expect(delete.hitTestable(), findsOneWidget);
      await tabTo(edit);
      if (size.width < 400) {
        await tester.sendKeyEvent(LogicalKeyboardKey.delete);
      } else {
        await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
        try {
          await tester.sendKeyEvent(LogicalKeyboardKey.f10);
        } finally {
          await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
        }
      }
      await tester.pumpAndSettle();
      expect(Focus.of(tester.element(delete)).hasPrimaryFocus, isTrue);
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(find.text('删除连接配置？'), findsOneWidget);
      expect(find.textContaining('实验室备用'), findsWidgets);
      final beforeDelete = controller.capabilities.selectedConfiguration;
      final operations = client.operations.length;
      await tester.tap(find.text('取消'));
      await tester.pumpAndSettle();
      expect(find.text('删除连接配置？'), findsNothing);
      expect(controller.capabilities.selectedConfiguration, same(beforeDelete));
      expect(controller.snapshot!.sessions.single.id, session);
      expect(client.operations, hasLength(operations));
      expect(find.text('实验室备用'), findsOneWidget);

      await tester.tap(find.text('实验室备用'));
      await tester.pumpAndSettle();
      expect(controller.capabilities.selectedConfiguration?.id, 'demo-lab');
      final deleteOperations = client.operations.length;
      await tester.tap(delete);
      await tester.pumpAndSettle();
      await tester.tap(find.text('确认'));
      await tester.pumpAndSettle();
      expect(controller.capabilities.selectedConfiguration?.id, 'demo-config');
      expect(controller.capabilities.ordinaryAutomation!.autoLogin, isTrue);
      expect(client.operations.skip(deleteOperations), [
        'configuration.remove',
      ]);
      expect(controller.snapshot!.sessions.single.id, session);
      expect(find.text('实验室备用'), findsNothing);

      await tester.tap(find.byTooltip('返回'));
      await tester.pumpAndSettle();
      expect(find.text('下次启动时使用「吉林大学」'), findsOneWidget);
      await activateSwitch('auto-reconnect-switch');
      expect(
        controller.capabilities.ordinaryAutomation!.autoReconnect,
        isFalse,
      );
      expect(controller.snapshot!.sessions.single.id, session);
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
    });
  }

  testWidgets('native demo modal blocks window controls until dismissed', (
    tester,
  ) async {
    final calls = <String>[];
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
      SidraviaWindowCommands.channel,
      (call) async {
        calls.add(call.method);
        return call.method == 'configureFrame'
            ? {'maximized': false, 'customFrame': true}
            : null;
      },
    );
    addTearDown(
      () => tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
        SidraviaWindowCommands.channel,
        null,
      ),
    );
    await tester.pumpWidget(const OfflineDemoApp());
    await tester.pumpAndSettle();
    final point = tester.getCenter(find.byTooltip('最小化'));
    await tester.tap(find.byTooltip('设置'));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.text('开源许可'));
    await tester.pump();
    await tester.tap(find.text('开源许可'));
    await tester.pumpAndSettle();
    expect(find.widgetWithText(LicenseBrowser, '开源许可'), findsOneWidget);
    await tester.tapAt(point);
    await tester.pumpAndSettle();
    expect(calls, isNot(contains('minimize')));
    expect(find.widgetWithText(LicenseBrowser, '开源许可'), findsNothing);
    await tester.tapAt(point);
    await tester.pumpAndSettle();
    expect(calls.where((call) => call == 'minimize'), hasLength(1));
    await tester.pumpWidget(const SizedBox.shrink());
  }, variant: TargetPlatformVariant({TargetPlatform.linux}));

  test(
    'offline account scenario supplies a snapshot and clears on switching',
    () async {
      final client = OfflineDemoClient();
      client.selectScenario('authenticated_business');
      final session = (await client.sessionList()).single;
      final query = client.queryBusiness(session.id);
      final snapshot = await query.result;
      expect(snapshot.sessionId, session.id);
      expect(snapshot.current, isTrue);
      expect(snapshot.statistics!.trafficBytes, 126418944);
      expect(snapshot.statistics!.balanceCents, 12345);
      expect(snapshot.messages, hasLength(2));
      expect(snapshot.messages.last.text, startsWith('Offline demo:'));
      await query.cancel();
      client.selectScenario('authenticated');
      final cleared = await client.queryBusiness(session.id).result;
      expect(cleared.statisticsSupported, isFalse);
      expect(cleared.textSupported, isFalse);
      expect(cleared.statistics, isNull);
      expect(cleared.messages, isEmpty);
      client.dispose();
    },
  );

  test(
    'offline reconnect preference waits for manual resume or restart',
    () async {
      final client = OfflineDemoClient();
      final before = (await client.sessionList()).single;
      await client.configurationSetAutoReconnect(
        configurationId: 'demo-config',
        autoReconnect: true,
      );

      final activeEnsure = await client.sessionEnsureRunning(before.id);
      expect(activeEnsure.id, before.id);
      expect(activeEnsure.revision, before.revision);
      expect(
        activeEnsure.authenticationEstablishedAt,
        before.authenticationEstablishedAt,
      );
      final activeStart = await client.sessionStartConfiguration('demo-config');
      expect(activeStart.id, before.id);
      expect(activeStart.revision, before.revision);

      await client.sessionStop(before.id);
      final resumed = await client.sessionEnsureRunning(before.id);
      expect(resumed.id, isNot(before.id));
      expect(resumed.state, SessionState.authenticated);

      client.selectScenario('stopping');
      final stopping = (await client.sessionList()).single;
      await client.configurationSetAutoReconnect(
        configurationId: 'demo-config',
        autoReconnect: false,
      );
      final stoppedResume = await client.sessionEnsureRunning(stopping.id);
      expect(stoppedResume.id, isNot(stopping.id));
      expect(stoppedResume.state, SessionState.authenticated);
      client.dispose();
    },
  );

  test(
    'offline metadata password and preferences preserve explicit binding',
    () async {
      final client = OfflineDemoClient()..selectScenario('empty');
      final policy = NetworkBindingPolicy.explicit('lo', '127.0.0.1');
      final created = await client.configurationCreate(
        networkBindingPolicy: policy,
        institutionProfileId: 'jlu-521d',
        username: 'u',
        password: 'p',
        autoLogin: false,
        autoReconnect: true,
        allowInsecureStorage: false,
      );
      final updated = await client.configurationUpdate(
        configurationId: created.id,
        institutionProfileId: 'jlu-521d',
        username: 'new',
        password: 'replacement',
      );
      expect(updated.networkBindingPolicy, policy);
      expect(
        (await client.configurationSetAutoLogin(
          configurationId: created.id,
          autoLogin: true,
        )).networkBindingPolicy,
        policy,
      );
      expect(
        (await client.configurationSetAutoReconnect(
          configurationId: created.id,
          autoReconnect: false,
        )).networkBindingPolicy,
        policy,
      );
      expect(
        (await client.configurationSetPassword(
          configurationId: created.id,
          password: 'new',
        )).networkBindingPolicy,
        policy,
      );
      client.dispose();
    },
  );

  test(
    'GUI create defaults agree with explicit demo input semantics',
    () async {
      final client = OfflineDemoClient()..selectScenario('empty');
      final c = GuiController(
        bootstrapper: OfflineDemoBootstrap(),
        connector: (_) async => client,
        pollDelay: const Duration(days: 1),
      );
      await c.start();
      expect(
        await c.createConfiguration(
          institutionProfileId: 'jlu-521d',
          username: 'u',
          password: 'p',
        ),
        isTrue,
      );
      expect(
        c.snapshot!.configurations.single.networkBindingPolicy,
        const NetworkBindingPolicy.automatic(),
      );
      expect(c.snapshot!.configurations.single.autoLogin, isFalse);
      expect(c.snapshot!.configurations.single.autoReconnect, isTrue);
      c.dispose();
      client.dispose();
      final explicit = OfflineDemoClient()..selectScenario('empty');
      final result = await explicit.configurationCreate(
        networkBindingPolicy: const NetworkBindingPolicy.automatic(),
        institutionProfileId: 'jlu-521d',
        username: 'u',
        password: 'p',
        autoLogin: true,
        autoReconnect: false,
        allowInsecureStorage: false,
      );
      expect(result.autoLogin, isTrue);
      expect(result.autoReconnect, isFalse);
      explicit.dispose();
    },
  );

  testWidgets(
    'developer controls switch actual state feed and theme outside shell',
    (tester) async {
      try {
        await tester.pumpWidget(const OfflineDemoApp());
        await tester.pumpAndSettle();
        await tester.tap(find.byTooltip('演示场景'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('无可用网络').last);
        await tester.pumpAndSettle();
        expect(find.text('无可用网络'), findsOneWidget);
        expect(find.text('暂无可用于认证的网络'), findsOneWidget);
        expect(find.text('网络恢复后将自动继续认证'), findsOneWidget);
        expect(find.text('取消等待'), findsOneWidget);
        await tester.tap(find.byTooltip('演示场景'));
        await tester.pumpAndSettle();
        final retryScenario = find.text('等待重试').last;
        await tester.ensureVisible(retryScenario);
        await tester.pumpAndSettle();
        await tester.tap(retryScenario);
        await tester.pumpAndSettle();
        expect(find.text('停止重试'), findsOneWidget);
        expect(find.text('等待重试'), findsOneWidget);
        expect(find.text('离线托盘预览'), findsNothing);
        expect(find.byType(HomeAnnouncementEntryView), findsOneWidget);
        expect(find.byKey(const ValueKey('home-notice')), findsOneWidget);
        expect(find.text('公告'), findsOneWidget);
        await tester.ensureVisible(find.byType(HomeAnnouncementEntryView));
        await tester.pump();
        await tester.tap(find.byType(HomeAnnouncementEntryView));
        await tester.pumpAndSettle();
        expect(find.text('离线公告占位预览'), findsOneWidget);
        await tester.tap(find.text('关闭'));
        await tester.pumpAndSettle();
        await tester.tap(find.byTooltip('演示外观'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('深色').last);
        await tester.pumpAndSettle();
        expect(
          Theme.of(tester.element(find.byType(HomePage))).brightness,
          Brightness.dark,
        );
      } finally {
        await school_dispatch.closeShellOwners(tester);
        await tester.pumpWidget(const SizedBox.shrink());
      }
    },
  );

  testWidgets(
    'interactive entry labels offline mode and uses the production shell',
    (tester) async {
      try {
        await tester.pumpWidget(const OfflineDemoApp());
        await tester.pumpAndSettle();
        expect(find.text('离线演示 · 勿输入真实账号或密码'), findsOneWidget);
        expect(find.byType(SidraviaShell), findsOneWidget);
        expect(find.byType(HomePage), findsOneWidget);
        expect(find.byType(HomeView), findsOneWidget);
        await tester.tap(find.text('断开连接'));
        await tester.pumpAndSettle();
        expect(find.text('未连接'), findsOneWidget);
        expect(find.text('已模拟断开连接；没有影响真实网络'), findsOneWidget);
      } finally {
        await school_dispatch.closeShellOwners(tester);
        await tester.pumpWidget(const SizedBox.shrink());
      }
    },
  );

  testWidgets(
    'production shell routes home configuration, settings, details and diagnostics',
    (tester) async {
      final client = OfflineDemoClient();
      final controller = offlineGuiController(client);
      await controller.start();
      await tester.pumpWidget(
        MaterialApp(
          theme: AppTheme.light(),
          home: SidraviaShell(controller: controller),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('吉林大学'));
      await tester.pumpAndSettle();
      expect(find.byType(ConfigurationPage), findsOneWidget);

      Rect controlBounds(String title) {
        final row = tester.widget<DesignFormRow>(
          find.widgetWithText(DesignFormRow, title),
        );
        return tester.getRect(find.byWidget(row.control));
      }

      final account = controlBounds('账号');
      final labelLeft = tester.getTopLeft(find.text('账号')).dx;
      expect(tester.getTopLeft(find.text('删除连接配置')).dx, labelLeft);
      for (final title in ['机构', '密码', '网卡']) {
        final control = controlBounds(title);
        expect(tester.getTopLeft(find.text(title)).dx, labelLeft);
        expect(
          tester.getCenter(find.text(title)).dy,
          closeTo(control.center.dy, 1),
        );
        expect(control.left, account.left);
        expect(control.size, account.size);
      }
      await tester.tap(find.text('更改'));
      await tester.pumpAndSettle();
      expect(controlBounds('密码').size, account.size);
      await tester.tap(find.text('取消更改'));
      await tester.pumpAndSettle();

      await tester.enterText(find.byType(TextField).first, 'demo-student02');
      await tester.ensureVisible(find.text('保存修改'));
      await tester.pump();
      await tester.tap(find.text('保存修改'));
      await tester.pumpAndSettle();
      expect(find.text('保存连接配置？'), findsOneWidget);
      await tester.tap(find.text('保存并断开'));
      await tester.pumpAndSettle();
      expect(find.byType(HomePage), findsOneWidget);
      expect(find.text('demo-student02'), findsOneWidget);
      expect(client.operations, contains('configuration.update'));

      await tester.tap(find.byTooltip('设置'));
      await tester.pumpAndSettle();
      expect(find.byType(SettingsPage), findsOneWidget);
      await tester.tap(find.text('连接配置'));
      await tester.pumpAndSettle();
      expect(find.byType(ConfigurationCatalogPage), findsOneWidget);
      await tester.tap(find.byTooltip('返回'));
      await tester.pumpAndSettle();
      expect(find.byType(SettingsPage), findsOneWidget);
      await tester.tap(find.byKey(const ValueKey('auto-login-switch')));
      await tester.pumpAndSettle();
      expect(controller.capabilities.ordinaryAutomation!.autoLogin, isTrue);
      expect(
        client.operations,
        contains('configuration.set_ordinary_automation'),
      );
      await tester.tap(find.byTooltip('返回'));
      await tester.pumpAndSettle();
      expect(find.byType(HomePage), findsOneWidget);

      expect(controller.snapshot!.sessions, isEmpty);
      await controller.startConfiguration('demo-config');
      await tester.pumpAndSettle();
      await tester.tap(find.text('连接与诊断'));
      await tester.pumpAndSettle();
      expect(find.byType(ConnectionDiagnosticsPage), findsOneWidget);
      await tester.tap(find.byTooltip('返回'));
      await tester.pumpAndSettle();
      expect(find.byType(HomePage), findsOneWidget);
      expect(tester.takeException(), isNull);
      await tester.pumpWidget(const SizedBox.shrink());
      controller.dispose();
      client.dispose();
    },
  );

  testWidgets(
    'production home buttons stop and restart through the fake typed client',
    (tester) async {
      final client = OfflineDemoClient();
      final controller = offlineGuiController(client);
      await controller.start();
      await tester.pumpWidget(
        MaterialApp(home: SidraviaShell(controller: controller)),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('断开连接'));
      await tester.pumpAndSettle();
      expect(find.text('未连接'), findsOneWidget);
      expect(
        controller.capabilities.retainedSession!.state,
        SessionState.suspended,
      );
      expect(client.operations.last, 'session.stop');
      await tester.tap(find.text('开始连接'));
      await tester.pumpAndSettle();
      expect(find.text('已连接'), findsOneWidget);
      expect(
        controller.capabilities.retainedSession!.state,
        SessionState.authenticated,
      );
      expect(client.operations.last, 'session.start_configuration');
      expect(client.feedback, contains('没有进行真实认证'));
      await tester.pumpWidget(const SizedBox.shrink());
      controller.dispose();
      client.dispose();
    },
  );
}
