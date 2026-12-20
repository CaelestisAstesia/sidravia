import '../../support/configuration_editing.dart';

import 'dart:async';
import 'dart:ui' show SemanticsAction;

import '../../support/pump_pending.dart';

import 'package:flutter/material.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/dev/offline_demo_client.dart';
import 'package:sidravia_gui/features/configuration/configuration_page.dart';
import 'package:sidravia_gui/features/home/home_page.dart';
import 'package:sidravia_gui/app/sidravia_shell.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';

import '../../support/offline_gui_controller.dart';

Future<void> open(WidgetTester tester, GuiController c) async {
  await tester.pumpWidget(MaterialApp(home: SidraviaShell(controller: c)));
  await tester.pumpAndSettle();
  await tester.tap(find.byKey(const ValueKey('home-configuration-button')));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('save stays centered and bounded in narrow and wide windows', (
    tester,
  ) async {
    final client = OfflineDemoClient();
    final c = offlineGuiController(client);
    await c.start();
    addTearDown(() => tester.binding.setSurfaceSize(null));
    try {
      for (final width in [360.0, 1440.0]) {
        await tester.binding.setSurfaceSize(Size(width, 800));
        await tester.pumpWidget(
          MaterialApp(
            theme: AppTheme.light(),
            home: Scaffold(
              body: ConfigurationPage(controller: c, onBack: () {}),
            ),
          ),
        );
        await tester.pumpAndSettle();
        final button = tester.getRect(
          find.widgetWithText(FilledButton, '保存修改'),
        );
        expect(button.width, lessThanOrEqualTo(320));
        expect(button.width, greaterThanOrEqualTo(300));
        expect(button.center.dx, closeTo(width / 2, .01));
        expect(tester.takeException(), isNull);
      }
    } finally {
      await tester.pumpWidget(const SizedBox.shrink());
      await c.close();
      c.dispose();
      client.dispose();
    }
  });
  for (final platform in [TargetPlatform.android, TargetPlatform.iOS]) {
    testWidgets(
      'configuration actions retain 48px touch targets on $platform',
      (tester) async {
        final client = OfflineDemoClient();
        final c = offlineGuiController(client);
        await c.start();
        try {
          await tester.pumpWidget(
            MaterialApp(
              theme: AppTheme.light(),
              home: SidraviaShell(controller: c),
            ),
          );
          await tester.pumpAndSettle();
          await tester.tap(
            find.byKey(const ValueKey('home-configuration-button')),
          );
          await tester.pumpAndSettle();
          for (final label in ['保存修改']) {
            final action = find.ancestor(
              of: find.text(label),
              matching: find.byWidgetPredicate((w) => w is ButtonStyleButton),
            );
            expect(tester.getSize(action).height, greaterThanOrEqualTo(48));
          }
          await tester.enterText(
            find.byType(TextField).first,
            'edited-demo-account',
          );
          await tester.pumpAndSettle();
          await tester.tap(find.text('保存修改'));
          await tester.pumpAndSettle();
          expect(find.byType(AlertDialog), findsOneWidget);
          for (final action
              in find
                  .descendant(
                    of: find.byType(AlertDialog),
                    matching: find.byWidgetPredicate(
                      (w) => w is ButtonStyleButton,
                    ),
                  )
                  .evaluate()) {
            expect(
              tester.getSize(find.byWidget(action.widget)).height,
              greaterThanOrEqualTo(48),
            );
          }
        } finally {
          await tester.pumpWidget(const SizedBox.shrink());
          await c.close();
          c.dispose();
          client.dispose();
        }
      },
      variant: TargetPlatformVariant({platform}),
    );
  }

  testWidgets(
    'unchanged configuration actions are disabled and edits enable them',
    (tester) async {
      final client = OfflineDemoClient();
      final c = GuiController(
        bootstrapper: OfflineDemoBootstrap(),
        connector: (_) async => client,
        pollDelay: const Duration(days: 1),
      );
      await c.start();
      try {
        await open(tester, c);
        FilledButton save() => tester.widget<FilledButton>(
          find.widgetWithText(FilledButton, '保存修改'),
        );
        expect(save().onPressed, isNull);
        expect(find.text('放弃修改'), findsNothing);
        final account = find.byType(TextField).first;
        final original = tester.widget<TextField>(account).controller!.text;
        await tester.enterText(account, 'another-demo-account');
        await tester.pumpAndSettle();
        expect(save().onPressed, isNotNull);
        await tester.tap(find.byTooltip('返回'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('继续编辑'));
        await tester.pumpAndSettle();
        expect(
          tester.widget<TextField>(account).controller!.text,
          'another-demo-account',
        );
        await tester.tap(find.byTooltip('返回'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('放弃修改'));
        await tester.pumpAndSettle();
        await open(tester, c);
        expect(tester.widget<TextField>(account).controller!.text, original);
        expect(save().onPressed, isNull);
        expect(client.operations, isNot(contains('configuration.update')));
      } finally {
        await tester.pumpWidget(const SizedBox.shrink());
        await c.close();
        c.dispose();
        client.dispose();
      }
    },
  );

  testWidgets('keyboard and toolbar reject multiline credential paste intact', (
    tester,
  ) async {
    final semanticsHandle = tester.ensureSemantics();
    var pasted = '';
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
      SystemChannels.platform,
      (call) async {
        if (call.method == 'Clipboard.getData') return {'text': pasted};
        if (call.method == 'Clipboard.hasStrings') return {'value': true};
        return null;
      },
    );
    final client = OfflineDemoClient();
    final c = GuiController(
      bootstrapper: OfflineDemoBootstrap(),
      connector: (_) async => client,
      pollDelay: const Duration(days: 1),
    );
    await c.start();
    try {
      await open(tester, c);
      await openPasswordEditor(tester);
      for (final field in [
        find.byType(TextField).first,
        find.byType(TextField).last,
      ]) {
        await tester.tap(field);
        await tester.pumpAndSettle();
        final before = tester.widget<TextField>(field).controller!.text;
        for (final raw in ['ab\ncd', 'ab\r\ncd']) {
          pasted = raw;
          await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
          await tester.sendKeyEvent(LogicalKeyboardKey.keyV);
          await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
          await tester.pumpAndSettle();
          expect(tester.widget<TextField>(field).controller!.text, before);
          expect(find.textContaining('输入中包含换行'), findsOneWidget);
        }
        final semanticField = find
            .ancestor(of: field, matching: find.byType(MergeSemantics))
            .first;
        final node = tester.getSemantics(semanticField);
        expect(node.getSemanticsData().flagsCollection.isTextField, isTrue);
        expect(
          node.getSemanticsData().hasAction(SemanticsAction.setText),
          isTrue,
        );
        for (final raw in ['ab\ncd', 'ab\r\ncd']) {
          pasted = raw;
          node.owner!.performAction(node.id, SemanticsAction.paste);
          await tester.pumpAndSettle();
          expect(tester.widget<TextField>(field).controller!.text, before);
          node.owner!.performAction(node.id, SemanticsAction.setText, raw);
          await tester.pumpAndSettle();
          expect(tester.widget<TextField>(field).controller!.text, before);
        }
        final editable = find.descendant(
          of: field,
          matching: find.byType(EditableText),
        );
        final state = tester.state<EditableTextState>(editable);
        state.showToolbar();
        await tester.pumpAndSettle();
        final toolbar = tester.widget<AdaptiveTextSelectionToolbar>(
          find.byType(AdaptiveTextSelectionToolbar).first,
        );
        toolbar.buttonItems!
            .singleWhere((item) => item.type == ContextMenuButtonType.paste)
            .onPressed!();
        await tester.pumpAndSettle();
        expect(tester.widget<TextField>(field).controller!.text, before);
      }
      await tester.pump();
      await tester.tap(find.text('保存修改'));
      await tester.pumpAndSettle();
      expect(client.operations, isNot(contains('configuration.update')));
      expect(find.byType(AlertDialog), findsNothing);
    } finally {
      await tester.pumpWidget(const SizedBox());
      await c.close();
      c.dispose();
      client.dispose();
      semanticsHandle.dispose();
      tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
        SystemChannels.platform,
        null,
      );
    }
  });

  testWidgets('invalid new credentials stay verbatim and send no mutation', (
    tester,
  ) async {
    final client = OfflineDemoClient();
    final c = GuiController(
      bootstrapper: OfflineDemoBootstrap(),
      connector: (_) async => client,
      pollDelay: const Duration(days: 1),
    );
    await c.start();
    try {
      await open(tester, c);
      for (final invalid in [' user', 'user ', 'a b', '中文', 'ａｂ１２！', 'a\tb']) {
        for (final password in [false, true]) {
          final username = password ? 'valid-user' : invalid;
          final secret = password ? invalid : 'valid-password!';
          await tester.enterText(find.byType(TextField).first, username);
          await openPasswordEditor(tester);
          await tester.enterText(find.byType(TextField).last, secret);
          await tester.pump();
          await tester.tap(find.text('保存修改'));
          await tester.pumpAndSettle();
          expect(find.textContaining('只能输入英文字母、数字和半角符号'), findsOneWidget);
          expect(find.byType(AlertDialog), findsNothing);
          expect(client.operations, isNot(contains('configuration.update')));
          expect(
            tester
                .widget<TextField>(find.byType(TextField).first)
                .controller!
                .text,
            username,
          );
          expect(
            tester
                .widget<TextField>(find.byType(TextField).last)
                .controller!
                .text,
            secret,
          );
        }
      }
    } finally {
      await tester.pumpWidget(const SizedBox());
      await c.close();
      c.dispose();
      client.dispose();
    }
  });

  testWidgets('unchanged legacy username is not normalized on password edit', (
    tester,
  ) async {
    final client = OfflineDemoClient()..selectScenario('suspended');
    final old = (await client.configurationList()).single;
    const legacy = '旧账号 ';
    await client.configurationUpdate(
      configurationId: old.id,
      institutionProfileId: old.institutionProfileId,
      username: legacy,
    );
    final initialUpdates = client.operations
        .where((v) => v == 'configuration.update')
        .length;
    final c = GuiController(
      bootstrapper: OfflineDemoBootstrap(),
      connector: (_) async => client,
      pollDelay: const Duration(days: 1),
    );
    await c.start();
    try {
      await open(tester, c);
      expect(
        tester.widget<TextField>(find.byType(TextField).first).controller!.text,
        legacy,
      );
      expect(
        client.operations.where((v) => v == 'configuration.update'),
        hasLength(initialUpdates),
      );
      await openPasswordEditor(tester);
      await tester.enterText(find.byType(TextField).last, 'new-password!');
      await tester.pump();
      await tester.tap(find.text('保存修改'));
      await tester.pumpAndSettle();
      expect(find.textContaining('只能输入英文字母、数字和半角符号'), findsNothing);
      await tester.tap(find.widgetWithText(TextButton, '保存').last);
      await tester.pumpAndSettle();
      expect(c.snapshot!.configurations.single.username, legacy);
      expect(
        client.operations.where((v) => v == 'configuration.update'),
        hasLength(initialUpdates + 1),
      );
    } finally {
      await tester.pumpWidget(const SizedBox());
      await c.close();
      c.dispose();
      client.dispose();
    }
  });

  for (final scenario in [
    'authenticated',
    'authenticating',
    'waiting_for_network',
    'waiting_before_retry',
    'suspended',
  ]) {
    testWidgets('save choices and atomic order for $scenario', (tester) async {
      final client = _DelayedStartClient()..selectScenario(scenario);
      final c = GuiController(
        bootstrapper: OfflineDemoBootstrap(),
        connector: (_) async => client,
        pollDelay: const Duration(days: 1),
      );
      await c.start();
      try {
        await open(tester, c);
        await tester.pump();
        await tester.tap(find.text('保存修改'));
        await tester.pump();
        expect(find.byType(AlertDialog), findsNothing);
        expect(client.operations, isNot(contains('configuration.update')));
        expect(find.byType(TextField), findsOneWidget);
        await openPasswordEditor(tester);
        await tester.enterText(find.byType(TextField).last, 'temporary');
        await tester.pump();
        await tester.tap(find.text('取消更改'));
        await tester.pumpAndSettle();
        expect(find.byType(TextField), findsOneWidget);
        await tester.enterText(find.byType(TextField).first, 'changed');
        await tester.pump();
        await tester.tap(find.text('保存修改'));
        await tester.pumpAndSettle();
        final active = scenario != 'suspended';
        expect(
          find.text(
            scenario == 'authenticated'
                ? '保存并断开'
                : active
                ? '保存并停止'
                : '保存',
          ),
          findsOneWidget,
        );
        expect(
          find.widgetWithText(FilledButton, active ? '保存并重新连接' : '保存并连接'),
          findsOneWidget,
        );
        await tester.tap(find.text('取消').last);
        await tester.pumpAndSettle();
        expect(client.operations, isNot(contains('configuration.update')));
        expect(
          tester
              .widget<TextField>(find.byType(TextField).first)
              .controller!
              .text,
          'changed',
        );
        await tester.pump();
        await tester.tap(find.text('保存修改'));
        await tester.pumpAndSettle();
        await tester.tap(find.text(active ? '保存并重新连接' : '保存并连接'));
        await pumpPending(tester);
        expect(find.byType(HomePage), findsOneWidget);
        expect(find.byType(CircularProgressIndicator), findsOneWidget);
        client.resume.complete();
        await tester.pumpAndSettle();
        expect(find.byType(HomePage), findsOneWidget);
        expect(
          client.operations.where((v) => v == 'configuration.update'),
          hasLength(1),
        );
        expect(
          client.operations.indexOf('configuration.update'),
          lessThan(client.operations.indexOf('session.start_configuration')),
        );
      } finally {
        await tester.pumpWidget(const SizedBox());
        await c.close();
        c.dispose();
        client.dispose();
      }
    });
  }
  testWidgets('first draft selects binding before atomic create, save only', (
    tester,
  ) async {
    final client = OfflineDemoClient()..selectScenario('empty');
    final c = GuiController(
      bootstrapper: OfflineDemoBootstrap(),
      connector: (_) async => client,
      pollDelay: const Duration(days: 1),
    );
    await c.start();
    try {
      await open(tester, c);
      await tester.enterText(find.byType(TextField).first, 'first');
      await openPasswordEditor(tester);
      await tester.enterText(find.byType(TextField).last, 'secret');
      await tester.ensureVisible(find.text('网卡'));
      await tester.pump();
      await tester.tap(find.text('网卡'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('模拟以太网 · 192.0.2.4/24'));
      await tester.pumpAndSettle();
      expect(c.snapshot!.configurations, isEmpty);
      await tester.ensureVisible(find.text('保存修改'));
      await tester.pump();
      await tester.tap(find.text('保存修改'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('保存'));
      await tester.pumpAndSettle();
      expect(find.byType(HomePage), findsOneWidget);
      expect(
        c.snapshot!.configurations.single.networkBindingPolicy,
        NetworkBindingPolicy.explicit('demo-iface', '192.0.2.4'),
      );
      expect(
        client.operations.where((v) => v == 'configuration.create'),
        hasLength(1),
      );
      expect(client.operations, isNot(contains('session.start_configuration')));
    } finally {
      await tester.pumpWidget(const SizedBox());
      await c.close();
      c.dispose();
      client.dispose();
    }
  });
  testWidgets('focused keyboard and header share dirty leave prompt', (
    tester,
  ) async {
    final client = OfflineDemoClient();
    final c = GuiController(
      bootstrapper: OfflineDemoBootstrap(),
      connector: (_) async => client,
      pollDelay: const Duration(days: 1),
    );
    await c.start();
    try {
      await open(tester, c);
      await tester.enterText(find.byType(TextField).first, 'draft');
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      expect(find.widgetWithText(FilledButton, '继续编辑'), findsOneWidget);
      await tester.tap(find.text('继续编辑'));
      await tester.pumpAndSettle();
      expect(find.byType(ConfigurationPage), findsOneWidget);
      await tester.tap(find.byTooltip('返回'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('放弃修改').last);
      await tester.pumpAndSettle();
      expect(find.byType(HomePage), findsOneWidget);
      expect(client.operations, isNot(contains('configuration.update')));
    } finally {
      await tester.pumpWidget(const SizedBox());
      await c.close();
      c.dispose();
      client.dispose();
    }
  });
  for (final mode in ['cleanup', 'unknown', 'refresh', 'connection']) {
    testWidgets('visible $mode outcome retains draft or returns home', (
      tester,
    ) async {
      final client = _FaultClient(mode);
      final c = GuiController(
        bootstrapper: OfflineDemoBootstrap(),
        connector: (_) async => client,
        pollDelay: const Duration(days: 1),
        reconnectDelay: const Duration(days: 1),
      );
      await c.start();
      try {
        await open(tester, c);
        await tester.enterText(find.byType(TextField).first, 'retained-draft');
        await openPasswordEditor(tester);
        await tester.enterText(
          find.byType(TextField).last,
          'retained-password',
        );
        await tester.pump();
        await tester.tap(find.text('保存修改'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('保存并重新连接'));
        await tester.pumpAndSettle();
        expect(client.updates, 1);
        if (mode == 'connection') {
          expect(find.byType(HomePage), findsOneWidget);
          expect(client.starts, 1);
          expect(c.notice, isNotNull);
        } else {
          expect(find.byType(ConfigurationPage), findsOneWidget);
          expect(client.starts, 0);
          expect(
            tester
                .widget<TextField>(find.byType(TextField).first)
                .controller!
                .text,
            'retained-draft',
          );
          expect(
            tester
                .widget<TextField>(find.byType(TextField).last)
                .controller!
                .text,
            'retained-password',
          );
          final message = mode == 'cleanup'
              ? '配置已提交，但旧会话清理失败。请先清理会话，再连接'
              : mode == 'unknown'
              ? '尚未确认保存结果，未自动连接。请在通信恢复后核对配置'
              : '配置已保存，但刷新失败，未自动连接。请在通信恢复后核对配置';
          await tester.ensureVisible(find.text(message));
          expect(find.text(message), findsOneWidget);
          if (mode != 'cleanup') {
            expect(
              tester.widget<TextField>(find.byType(TextField).first).enabled,
              isFalse,
            );
          }
        }
      } finally {
        await tester.pumpWidget(const SizedBox());
        await c.close();
        c.dispose();
        client.dispose();
      }
    });
  }
  for (final width in [360.0, 400.0]) {
    testWidgets(
      'missing credential and long unavailable binding at $width scale 2',
      (tester) async {
        await tester.binding.setSurfaceSize(Size(width, 800));
        addTearDown(() => tester.binding.setSurfaceSize(null));
        final client = _FaultClient('missing');
        final c = GuiController(
          bootstrapper: OfflineDemoBootstrap(),
          connector: (_) async => client,
          pollDelay: const Duration(days: 1),
        );
        await c.start();
        try {
          await tester.pumpWidget(
            MaterialApp(
              builder: (context, child) => MediaQuery(
                data: MediaQuery.of(context)
                    .copyWith(textScaler: const TextScaler.linear(2)),
                child: child!,
              ),
              home: Scaffold(
                body: ConfigurationPage(controller: c, onBack: () {}),
              ),
            ),
          );
          await tester.pumpAndSettle();
          expect(find.textContaining('密码已保存'), findsNothing);
          expect(find.byType(TextField), findsNWidgets(2));
          await tester.ensureVisible(find.text('网卡'));
          await tester.pump();
          await tester.tap(find.text('网卡'));
          await tester.pumpAndSettle();
          expect(find.textContaining('指定绑定已不可用'), findsOneWidget);
          expect(
            c.snapshot!.configurations.single.networkBindingPolicy.interfaceId,
            _longId,
          );
          await tester.ensureVisible(find.text('保存修改'));
          await tester.pumpAndSettle();
          expect(tester.takeException(), isNull);
        } finally {
          await tester.pumpWidget(const SizedBox());
          await c.close();
          c.dispose();
          client.dispose();
        }
      },
    );
  }
}

const _longId =
    'unavailable-interface-with-a-very-long-stable-identity-abcdefghijklmnopqrstuvwxyz';

class _FaultClient extends OfflineDemoClient {
  _FaultClient(this.mode);
  final String mode;
  bool written = false;
  int updates = 0, starts = 0;
  @override
  Future<List<ConfigurationSummary>> configurationList() async {
    final rows = await super.configurationList();
    if (mode != 'missing') return rows;
    final c = rows.single;
    return [
      ConfigurationSummary(
        id: c.id,
        displayName: c.displayName,
        institutionProfileId: c.institutionProfileId,
        institutionDisplayName: c.institutionDisplayName,
        authenticationProtocolId: c.authenticationProtocolId,
        username: c.username,
        credentialStored: false,
        storageProtection: c.storageProtection,
        networkBindingPolicy: NetworkBindingPolicy.explicit(
          _longId,
          '192.0.2.99',
        ),
      ),
    ];
  }

  @override
  Future<DaemonStatus> daemonStatus() async {
    if (written && mode == 'refresh') {
      throw const IpcTransportException('ipc_disconnected');
    }
    return super.daemonStatus();
  }

  @override
  Future<ConfigurationSummary> configurationUpdate({
    required String configurationId,
    required String institutionProfileId,
    required String username,
    String? password,
    NetworkBindingPolicy? networkBindingPolicy,
    bool allowInsecureStorage = false,
  }) async {
    updates++;
    final result = await super.configurationUpdate(
      configurationId: configurationId,
      institutionProfileId: institutionProfileId,
      username: username,
      password: password,
      networkBindingPolicy: networkBindingPolicy,
      allowInsecureStorage: allowInsecureStorage,
    );
    written = true;
    if (mode == 'cleanup') {
      throw const IpcRequestFailure(
        'configuration_session_invalidation_failed',
      );
    }
    if (mode == 'unknown') {
      throw const IpcTransportException('ipc_disconnected');
    }
    return result;
  }

  @override
  Future<SessionSummary> sessionStartConfiguration(
    String configurationId,
  ) async {
    starts++;
    if (mode == 'connection') throw const IpcRequestFailure('invalid_state');
    return super.sessionStartConfiguration(configurationId);
  }
}

class _DelayedStartClient extends OfflineDemoClient {
  final resume = Completer<void>();
  @override
  Future<SessionSummary> sessionStartConfiguration(String id) async {
    await resume.future;
    return super.sessionStartConfiguration(id);
  }
}
