import 'dart:async';
import 'dart:io';
import 'dart:ui' as ui;

import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/dev/offline_demo_client.dart';
import 'package:sidravia_gui/features/configuration/override_editor.dart';
import 'package:sidravia_gui/features/home/home_page.dart';
import 'package:sidravia_gui/app/sidravia_shell.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';
import 'package:sidravia_gui/ipc/state_models.dart';
import 'package:sidravia_gui/ipc/state_subscription.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

import '../../support/offline_gui_controller.dart';
import '../../support/capture_fonts.dart';
import '../../support/connection_state_fixture.dart' as fixture;

const original = '{"schemaVersion":1,"hostName":"sample"}';
const changed = '{"schemaVersion":1,"hostName":"new"}';

class _OverrideClient extends OfflineDemoClient
    implements SidraviaOverrideClient {
  String? document = original;
  bool includeOther = false;
  String? sessionOwner;
  SessionState sessionState = SessionState.suspended;
  bool unreadable = false, exists = true, failRefreshAfterCreate = false;
  bool legacy = false, _failNextList = false;
  bool fallbackToPlaintext = false;
  ConfigurationPasswordStorage? passwordStorage;
  String? readBackId;
  Map<String, Object?>? submission;
  String? startVersion, unversionedStartId;
  String _id = 'demo-config', _version = 'initial';
  @override
  Future<List<SessionSummary>> sessionList() async => [
    if (sessionOwner != null)
      fixture.session(sessionState, configurationId: sessionOwner),
  ];
  @override
  Future<List<InstitutionProfile>> profileList() async => [
    InstitutionProfile(
      id: 'jlu-521d',
      displayName: '吉林大学',
      protocolId: 'drcom521d',
      overrideSchemaVersion: legacy ? 0 : 1,
    ),
  ];
  ConfigurationSummary _summary() => ConfigurationSummary(
    id: _id,
    displayName: '',
    institutionProfileId: 'jlu-521d',
    institutionDisplayName: '吉林大学',
    authenticationProtocolId: 'drcom521d',
    username: 'student01',
    credentialStored: true,
    storageProtection: 'protected',
    passwordStorage: passwordStorage,
    version: legacy ? null : _version,
    overrideState: legacy
        ? null
        : unreadable
        ? 'invalid'
        : document == null
        ? 'none'
        : 'enabled',
    overrideSchemaVersion: legacy ? 0 : 1,
  );
  @override
  Future<List<ConfigurationSummary>> configurationList() async {
    if (_failNextList) {
      _failNextList = false;
      throw const IpcTransportException('ipc_disconnected');
    }
    return [
      if (includeOther) fixture.otherConfiguration,
      if (exists) _summary(),
    ];
  }

  @override
  Future<ConfigurationOverride> configurationOverride(
    String id, {
    String? expectedDocument,
  }) async {
    readBackId = id;
    return (
      configuration: _summary(),
      document: unreadable ? null : document,
      matchesDocument: expectedDocument == null
          ? null
          : document == expectedDocument,
    );
  }

  @override
  Future<OverrideValidation> validateOverride(
    String profile,
    String value,
  ) async =>
      (valid: value == changed, field: value == changed ? null : 'hostName');
  @override
  Future<ConfigurationSummary> saveConfigurationEdit(
    Map<String, Object?> fields, {
    required bool creating,
    required bool allowInsecureStorage,
  }) async {
    submission = fields;
    if (fields.containsKey('password')) {
      passwordStorage =
          fields['passwordStorage'] == 'plaintext' || fallbackToPlaintext
          ? ConfigurationPasswordStorage.plaintext
          : ConfigurationPasswordStorage.keyring;
    }
    document = fields['overrideDocument'] as String?;
    unreadable = false;
    exists = true;
    if (creating) _id = 'created-config';
    _version = creating ? 'created' : 'saved';
    _failNextList = creating && failRefreshAfterCreate;
    return _summary();
  }

  @override
  Future<SessionSummary> sessionStartConfiguration(String id) {
    unversionedStartId = id;
    return super.sessionStartConfiguration('demo-config');
  }

  @override
  Future<SessionSummary> startConfigurationVersion(
    String id,
    String version,
  ) async {
    startVersion = version;
    return super.sessionStartConfiguration(id);
  }
}

class _LiveOverrideClient extends _OverrideClient
    implements SidraviaStateClient {
  @override
  Future<StateSubscription> subscribeStateEvents() async => _QuietSubscription(
    StateBootstrap(sessions: [], network: await networkInterfaces()),
  );
}

class _QuietSubscription implements StateSubscription {
  _QuietSubscription(this.initial);
  @override
  final StateBootstrap initial;
  final _events = StreamController<StateEvent>.broadcast(sync: true);
  @override
  Stream<StateEvent> get events => _events.stream;
  @override
  Future<void> close() async {
    final closing = _events.close();
    if (_events.hasListener) await closing;
  }
}

Future<void> _tap(WidgetTester tester, Finder target) async {
  await tester.ensureVisible(target);
  await tester.pump();
  await tester.tap(target);
  await tester.pumpAndSettle();
}

Future<void> _openOverride(WidgetTester tester) =>
    _tap(tester, find.text('协议上报覆写'));

Future<void> _openConfiguration(WidgetTester tester) =>
    _tap(tester, find.byKey(const ValueKey('home-configuration-button')));

Future<void> _finishAndSave(WidgetTester tester) async {
  await _tap(tester, find.text('保存修改'));
  await _tap(tester, find.text('保存修改'));
  await _tap(tester, find.text('保存'));
}

void main() {
  for (final (size, dark) in [
    (const Size(320, 560), false),
    (const Size(320, 560), true),
    (const Size(960, 700), false),
    (const Size(960, 700), true),
  ]) {
    testWidgets('choose a versioned configuration at ${size.width} dark=$dark', (
      tester,
    ) async {
      const captureDirectory = String.fromEnvironment(
        'CONFIGURATION_CAPTURE_OUTPUT',
      );
      await tester.binding.setSurfaceSize(size);
      addTearDown(() => tester.binding.setSurfaceSize(null));
      if (captureDirectory.isNotEmpty) {
        await tester.runAsync(() => loadCaptureFonts(forCapture: true));
      }
      final client = _OverrideClient()..includeOther = true;
      final controller = offlineGuiController(client);
      await controller.start();
      const captureKey = ValueKey('configuration-capture');
      try {
        await tester.pumpWidget(
          RepaintBoundary(
            key: captureKey,
            child: MaterialApp(
              theme: dark ? AppTheme.dark() : AppTheme.light(),
              debugShowCheckedModeBanner: false,
              home: SidraviaShell(controller: controller),
            ),
          ),
        );
        await tester.pumpAndSettle();
        await _tap(tester, find.text('选择配置'));
        final connect = find.widgetWithText(FilledButton, '连接');
        expect(tester.widget<FilledButton>(connect).onPressed, isNull);
        await _tap(tester, find.text('student01'));
        expect(client.startVersion, isNull);
        expect(connect.hitTestable(), findsOneWidget);
        if (captureDirectory.isNotEmpty) {
          final boundary = tester.renderObject<RenderRepaintBoundary>(
            find.byKey(captureKey),
          );
          await tester.runAsync(() async {
            final image = await boundary.toImage();
            final png = (await image.toByteData(
              format: ui.ImageByteFormat.png,
            ))!;
            await File(
              '$captureDirectory/${size.width.toInt()}-${dark ? 'dark' : 'light'}.png',
            ).writeAsBytes(png.buffer.asUint8List());
            image.dispose();
          });
        }
        await _tap(tester, connect);
        expect(client.startVersion, 'initial');
        expect(client.unversionedStartId, isNull);
        expect(tester.takeException(), isNull);
      } finally {
        await tester.pumpWidget(const SizedBox.shrink());
        await controller.close();
        controller.dispose();
        client.dispose();
      }
    });
  }

  for (final deleted in [false, true]) {
    testWidgets(
      'selected target cannot start after catalog refresh deleted=$deleted',
      (tester) async {
        final client = _OverrideClient()..includeOther = true;
        final controller = offlineGuiController(client);
        await controller.start();
        try {
          await tester.pumpWidget(
            MaterialApp(home: SidraviaShell(controller: controller)),
          );
          await tester.pumpAndSettle();
          await _tap(tester, find.text('选择配置'));
          await _tap(tester, find.text('student01'));
          final confirm = find.widgetWithText(FilledButton, '连接');
          final oldConfirm = tester.widget<FilledButton>(confirm).onPressed!;
          final generation = controller.connectionGeneration;
          if (deleted) {
            client.exists = false;
          } else {
            client._version = 'updated';
          }
          await tester.pump(controller.pollDelay);
          await tester.pumpAndSettle();
          expect(controller.connectionGeneration, generation);
          expect(tester.widget<FilledButton>(confirm).onPressed, isNull);
          oldConfirm();
          await tester.pumpAndSettle();
          expect(client.startVersion, isNull);
          expect(client.unversionedStartId, isNull);
        } finally {
          await tester.pumpWidget(const SizedBox.shrink());
          await controller.close();
          controller.dispose();
          client.dispose();
        }
      },
    );
  }

  for (final otherActive in [false, true]) {
    testWidgets(
      'save and connect respects the active account otherActive=$otherActive',
      (tester) async {
        final client = _OverrideClient()..includeOther = true;
        if (otherActive) {
          client.sessionOwner = 'other';
          client.sessionState = SessionState.authenticated;
        }
        final controller = offlineGuiController(client);
        await controller.start();
        try {
          await tester.pumpWidget(
            MaterialApp(home: SidraviaShell(controller: controller)),
          );
          await tester.pumpAndSettle();
          await _openConfiguration(tester);
          await _tap(tester, find.byTooltip('编辑 student01'));
          await tester.enterText(find.byType(TextField).first, 'student02');
          await tester.pumpAndSettle();
          await _tap(tester, find.text('保存修改'));
          final connect = find.widgetWithText(FilledButton, '保存并连接');
          if (otherActive) {
            expect(tester.widget<FilledButton>(connect).onPressed, isNull);
            await _tap(tester, find.text('保存'));
            expect(
              controller.capabilities.activeSessions.single.configurationId,
              'other',
            );
            expect(client.startVersion, isNull);
          } else {
            await _tap(tester, connect);
            expect(client.startVersion, 'saved');
          }
          expect(client.submission?['configurationId'], 'demo-config');
          expect(client.unversionedStartId, isNull);
        } finally {
          await tester.pumpWidget(const SizedBox.shrink());
          await controller.close();
          controller.dispose();
          client.dispose();
        }
      },
    );
  }
  testWidgets(
    'global automatic login leaves both configuration records intact',
    (tester) async {
      final client = _OverrideClient()..includeOther = true;
      final controller = offlineGuiController(client);
      await controller.start();
      try {
        await tester.pumpWidget(
          MaterialApp(home: SidraviaShell(controller: controller)),
        );
        await tester.pumpAndSettle();
        await _tap(tester, find.byTooltip('设置'));
        final policy = find.byKey(const ValueKey('auto-login-switch'));
        expect(tester.widget<DesignSwitch>(policy).onChanged, isNotNull);
        await _tap(tester, policy);
        expect(controller.capabilities.ordinaryAutomation?.autoLogin, isTrue);
        expect(client.submission, isNull);
        expect(client.startVersion, isNull);
      } finally {
        await tester.pumpWidget(const SizedBox.shrink());
        await controller.close();
        controller.dispose();
        client.dispose();
      }
    },
  );

  for (final stale in [false, true]) {
    testWidgets(
      'edit selected configuration after catalog changes stale=$stale',
      (tester) async {
        final client = _OverrideClient()
          ..includeOther = true
          ..sessionOwner = 'other';
        final controller = offlineGuiController(client);
        await controller.start();
        try {
          await tester.pumpWidget(
            MaterialApp(home: SidraviaShell(controller: controller)),
          );
          await tester.pumpAndSettle();
          await _tap(tester, find.byTooltip('设置'));
          await _tap(tester, find.text('连接配置'));
          await _tap(tester, find.byTooltip('编辑 student01'));
          await tester.enterText(find.byType(TextField).first, 'edited');
          client.includeOther = false;
          if (stale) client._version = 'changed-by-ctl';
          await controller.retry();
          await tester.pumpAndSettle();
          if (stale) {
            expect(find.textContaining('已被其他客户端更改'), findsOneWidget);
            expect(client.submission, isNull);
          } else {
            await _tap(tester, find.text('保存修改'));
            await _tap(tester, find.text('保存'));
            expect(client.submission, {
              'configurationId': 'demo-config',
              'expectedVersion': 'initial',
              'username': 'edited',
            });
            expect(client.startVersion, isNull);
          }
        } finally {
          await tester.pumpWidget(const SizedBox.shrink());
          await controller.close();
          controller.dispose();
          client.dispose();
        }
      },
    );
  }
  testWidgets('password storage choice only accompanies a new password', (
    tester,
  ) async {
    final client = _OverrideClient();
    final controller = offlineGuiController(client);
    await controller.start();
    try {
      await tester.pumpWidget(
        MaterialApp(home: SidraviaShell(controller: controller)),
      );
      await tester.pumpAndSettle();
      await _openConfiguration(tester);
      expect(find.text('密码保存方式'), findsNothing);
      await _tap(tester, find.text('更改'));
      expect(find.text('系统密钥环'), findsOneWidget);
      await _tap(tester, find.byKey(const ValueKey('password-storage-switch')));
      expect(find.text('本地明文存储'), findsOneWidget);
      expect(client.submission, isNull);
      await _tap(tester, find.text('取消更改'));
      expect(find.text('密码保存方式'), findsNothing);

      await _tap(tester, find.text('更改'));
      expect(find.text('系统密钥环'), findsOneWidget);
      await _tap(tester, find.byKey(const ValueKey('password-storage-switch')));
      expect(find.text('本地明文存储'), findsOneWidget);
      expect(client.submission, isNull);
      await tester.enterText(find.byType(TextField).last, 'synthetic-password');
      await tester.pumpAndSettle();
      await _tap(tester, find.text('保存修改'));
      expect(find.text('密码将以明文保存在权限受限的配置文件中。'), findsOneWidget);
      await _tap(tester, find.text('保存'));
      expect(client.submission, {
        'configurationId': 'demo-config',
        'expectedVersion': 'initial',
        'password': 'synthetic-password',
        'passwordStorage': 'plaintext',
      });
      await _openConfiguration(tester);
      expect(find.text('已保存密码（明文）'), findsOneWidget);
      expect(find.text('密码保存方式'), findsNothing);
      await _tap(tester, find.text('更改'));
      await _tap(tester, find.byKey(const ValueKey('password-storage-switch')));
      expect(find.text('本地明文存储'), findsOneWidget);
      await tester.enterText(find.byType(TextField).first, 'student02');
      await tester.pumpAndSettle();
      await _tap(tester, find.text('保存修改'));
      await _tap(tester, find.text('保存'));
      expect(client.submission!.containsKey('passwordStorage'), isFalse);
      expect(client.submission!.containsKey('password'), isFalse);
      expect(client.passwordStorage, ConfigurationPasswordStorage.plaintext);
      await _openConfiguration(tester);
      expect(find.text('已保存密码（明文）'), findsOneWidget);
      await _tap(tester, find.text('更改'));
      final toggle = find.byKey(const ValueKey('password-storage-switch'));
      await _tap(tester, toggle);
      await _tap(tester, toggle);
      expect(find.text('系统密钥环'), findsOneWidget);
      await tester.enterText(find.byType(TextField).last, 'synthetic-keyring');
      await tester.pumpAndSettle();
      await _tap(tester, find.text('保存修改'));
      await _tap(tester, find.text('保存'));
      expect(client.submission!['passwordStorage'], 'keyring');
      expect(client.passwordStorage, ConfigurationPasswordStorage.keyring);
      await _openConfiguration(tester);
      expect(find.text('已保存密码（系统密钥环）'), findsOneWidget);
    } finally {
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
      client.dispose();
    }
  });

  for (final (useWallet, dark) in [
    (false, false),
    (true, false),
    (false, true),
    (true, true),
  ]) {
    testWidgets(
      'portable password choice and warning keyring=$useWallet dark=$dark',
      (tester) async {
        tester.view.devicePixelRatio = 1;
        tester.view.physicalSize = dark
            ? const Size(360, 680)
            : const Size(960, 720);
        addTearDown(tester.view.resetPhysicalSize);
        addTearDown(tester.view.resetDevicePixelRatio);
        final client = _OverrideClient()..exists = false;
        final controller = GuiController(
          portable: true,
          bootstrapper: OfflineDemoBootstrap(),
          connector: (_) async => client,
        );
        await controller.start();
        try {
          await tester.pumpWidget(
            MaterialApp(
              theme: dark ? ThemeData.dark() : ThemeData.light(),
              home: SidraviaShell(controller: controller),
            ),
          );
          await tester.pumpAndSettle();
          await _openConfiguration(tester);
          expect(find.text('本地明文存储'), findsOneWidget);
          if (useWallet) {
            await _tap(
              tester,
              find.byKey(const ValueKey('password-storage-switch')),
            );
          }
          await tester.enterText(find.byType(TextField).first, 'student01');
          await tester.enterText(
            find.byType(TextField).last,
            'synthetic-password',
          );
          await tester.pumpAndSettle();
          await _tap(tester, find.text('保存修改'));
          expect(
            find.textContaining(useWallet ? '移动或复制目录后需重新输入' : '复制目录也会复制密码'),
            findsOneWidget,
          );
          await _tap(tester, find.text('保存'));
          expect(
            client.submission!['passwordStorage'],
            useWallet ? 'keyring' : 'plaintext',
          );
          await _openConfiguration(tester);
          await _tap(tester, find.text('更改'));
          expect(find.text(useWallet ? '系统密钥环' : '本地明文存储'), findsOneWidget);
        } finally {
          await tester.pumpWidget(const SizedBox.shrink());
          await controller.close();
          controller.dispose();
          client.dispose();
        }
      },
    );
  }

  testWidgets('default password storage reports fallback from the receipt', (
    tester,
  ) async {
    final client = _OverrideClient()
      ..exists = false
      ..fallbackToPlaintext = true;
    final controller = offlineGuiController(client);
    await controller.start();
    try {
      await tester.pumpWidget(
        MaterialApp(home: SidraviaShell(controller: controller)),
      );
      await tester.pumpAndSettle();
      await _openConfiguration(tester);
      expect(find.text('系统密钥环'), findsOneWidget);
      await tester.enterText(find.byType(TextField).first, 'student01');
      await tester.enterText(find.byType(TextField).last, 'synthetic-password');
      await tester.pumpAndSettle();
      await _tap(tester, find.text('保存修改'));
      await _tap(tester, find.text('保存'));
      expect(client.submission!['passwordStorage'], 'keyring');
      expect(controller.notice, '系统密钥环不可用，密码已用明文保存在权限受限的配置文件中。');
    } finally {
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
      client.dispose();
    }
  });

  test('formatter preserves field order, escapes and numeric spelling and rejects decoded duplicate names', () {
    expect(
      formatOverride(r'{"z":[1e20,"\u4e2d"],"n":-0}'),
      '{\n  "z": [\n    1e20,\n    "\\u4e2d"\n  ],\n  "n": -0\n}',
    );
    expect(() => formatOverride(r'{"x":1,"\u0078":2}'), throwsFormatException);
    expect(overrideSyntaxError('{"x":\n!}'), contains('第 2 行'));
  });

  test('formatter refuses output that would exceed the document limit', () {
    final input = '{"x":${'[' * 150}0${']' * 150}}';
    expect(() => formatOverride(input), throwsFormatException);
  });

  test('saved configuration refreshes without a session event', () async {
    final client = _LiveOverrideClient();
    final controller = offlineGuiController(client);
    try {
      await controller.start();
      expect(controller.capabilities.configuration?.overrideState, 'enabled');
      final updated = Completer<void>();
      controller.addListener(() {
        if (!updated.isCompleted &&
            controller.capabilities.configuration?.version ==
                'changed by another client') {
          updated.complete();
        }
      });
      client.document = null;
      client._version = 'changed by another client';
      await updated.future.timeout(const Duration(seconds: 8));
      expect(controller.capabilities.configuration?.overrideState, 'none');
    } finally {
      await controller.close();
      controller.dispose();
      client.dispose();
    }
  });

  testWidgets('formatting is reversible in a narrow dark editor', (
    tester,
  ) async {
    await tester.binding.setSurfaceSize(const Size(360, 840));
    addTearDown(() => tester.binding.setSurfaceSize(null));
    final client = _OverrideClient();
    final controller = GuiController(
      bootstrapper: OfflineDemoBootstrap(),
      connector: (_) async => client,
      pollDelay: const Duration(days: 1),
    );
    await controller.start();
    try {
      await tester.pumpWidget(
        MaterialApp(
          theme: AppTheme.dark(),
          builder: (context, child) => MediaQuery(
            data: MediaQuery.of(context)
                .copyWith(textScaler: const TextScaler.linear(1.6)),
            child: child!,
          ),
          home: SidraviaShell(controller: controller),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('协议覆写已启用'), findsOneWidget);
      await _openConfiguration(tester);
      await _openOverride(tester);
      await tester.ensureVisible(find.text('格式化'));
      await tester.pump();
      await tester.tap(find.text('格式化'));
      await tester.pumpAndSettle();
      final field = tester.widget<TextField>(find.byType(TextField));
      expect(field.controller!.text, contains('\n  "schemaVersion"'));
      await _tap(tester, find.byTooltip('撤销'));
      expect(field.controller!.text, original);
      await _tap(tester, find.byTooltip('重做'));
      expect(field.controller!.text, formatOverride(original));
      await tester.enterText(find.byType(TextField), changed);
      await tester.tap(find.text('格式化'));
      await tester.pump();
      expect(field.controller!.text, formatOverride(changed));
      await tester.tap(find.byTooltip('撤销'));
      await tester.pump();
      expect(field.controller!.text, changed);
      await tester.showKeyboard(find.byType(TextField));
      tester.testTextInput.updateEditingValue(
        const TextEditingValue(
          text: changed,
          selection: TextSelection.collapsed(offset: 20),
          composing: TextRange(start: 17, end: 20),
        ),
      );
      await tester.pump();
      expect(
        tester
            .widget<OutlinedButton>(find.widgetWithText(OutlinedButton, '格式化'))
            .onPressed,
        isNull,
      );
      expect(tester.takeException(), isNull);
      expect(client.submission, isNull);
    } finally {
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
      client.dispose();
    }
  });

  test('home keeps the cleanup hint after a persisted clear', () {
    final client = _OverrideClient()..document = null;
    final config = client._summary();
    final session = SessionSummary(
      id: 's',
      displayName: '',
      accountName: 'user',
      intent: SessionIntent.maintainAuthentication,
      state: SessionState.stopping,
      cleanupRequired: true,
      hasProtocolOverride: true,
    );
    expect(
      projectOverrideStatus(config, [session], fresh: true),
      contains('旧会话尚未清理'),
    );
    expect(
      projectOverrideStatus(config, [session], fresh: false),
      startsWith('上次读取'),
    );
    expect(projectOverrideStatus(config, [], fresh: true), isNull);
    client.dispose();
  });

  testWidgets(
    'configuration entry, discard, and version-bound save work together',
    (tester) async {
      final client = _OverrideClient();
      final controller = GuiController(
        bootstrapper: OfflineDemoBootstrap(),
        connector: (_) async => client,
        pollDelay: const Duration(days: 1),
      );
      await controller.start();
      try {
        await tester.pumpWidget(
          MaterialApp(home: SidraviaShell(controller: controller)),
        );
        await tester.pumpAndSettle();
        await _openConfiguration(tester);
        await _openOverride(tester);
        expect(
          tester.widget<TextField>(find.byType(TextField)).controller!.text,
          original,
        );
        await tester.enterText(find.byType(TextField), '{');
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pumpAndSettle();
        expect(find.text('放弃未保存的修改？'), findsOneWidget);
        await _tap(tester, find.text('继续编辑'));
        expect(
          tester.widget<TextField>(find.byType(TextField)).controller!.text,
          '{',
        );
        await _tap(tester, find.byTooltip('返回'));
        await _tap(tester, find.text('放弃修改'));
        expect(client.submission, isNull);
        await _openOverride(tester);
        expect(
          tester.widget<TextField>(find.byType(TextField)).controller!.text,
          original,
        );
        await tester.enterText(find.byType(TextField), changed);
        await _tap(tester, find.text('保存修改'));
        await tester.ensureVisible(find.text('保存修改'));
        await tester.pump();
        await tester.tap(find.text('保存修改'));
        await tester.pumpAndSettle();
        await tester.tap(find.text('保存并连接'));
        await tester.pumpAndSettle();
        expect(client.submission, {
          'configurationId': 'demo-config',
          'expectedVersion': 'initial',
          'overrideDocument': changed,
        });
        expect(client.startVersion, 'saved');
        expect(client.unversionedStartId, isNull);
      } finally {
        await tester.pumpWidget(const SizedBox.shrink());
        await controller.close();
        controller.dispose();
        client.dispose();
      }
    },
  );
  for (final unreadable in [false, true]) {
    testWidgets(
      'confirmed clear remains distinct from JSON replacement ($unreadable)',
      (tester) async {
        final client = _OverrideClient()..unreadable = unreadable;
        final controller = GuiController(
          bootstrapper: OfflineDemoBootstrap(),
          connector: (_) async => client,
          pollDelay: const Duration(days: 1),
        );
        await controller.start();
        try {
          await tester.pumpWidget(
            MaterialApp(home: SidraviaShell(controller: controller)),
          );
          await tester.pumpAndSettle();
          await _openConfiguration(tester);
          await _openOverride(tester);
          await _tap(tester, find.text('恢复协议默认值'));
          await _tap(tester, find.text('确认'));
          if (unreadable) {
            expect(
              tester.widget<TextField>(find.byType(TextField)).readOnly,
              isTrue,
            );
          } else {
            final template = tester
                .widget<TextField>(find.byType(TextField))
                .controller!
                .text;
            await tester.enterText(find.byType(TextField), changed);
            await _tap(tester, find.byTooltip('撤销'));
            expect(
              tester.widget<TextField>(find.byType(TextField)).controller!.text,
              template,
            );
          }
          await _finishAndSave(tester);
          expect(client.submission, {
            'configurationId': 'demo-config',
            'expectedVersion': 'initial',
            'protocolContextOverride': null,
          });
        } finally {
          await tester.pumpWidget(const SizedBox.shrink());
          await controller.close();
          controller.dispose();
          client.dispose();
        }
      },
    );
  }

  for (final creating in [false, true]) {
    testWidgets(
      'save and connect works with an unversioned core (creating: $creating)',
      (tester) async {
        final client = _OverrideClient()
          ..exists = !creating
          ..legacy = true
          ..document = null;
        final controller = GuiController(
          bootstrapper: OfflineDemoBootstrap(),
          connector: (_) async => client,
          pollDelay: const Duration(days: 1),
        );
        await controller.start();
        try {
          await tester.pumpWidget(
            MaterialApp(home: SidraviaShell(controller: controller)),
          );
          await tester.pumpAndSettle();
          await _openConfiguration(tester);
          await tester.enterText(find.byType(TextField).first, 'student02');
          if (creating) {
            await tester.enterText(
              find.byType(TextField).last,
              'synthetic-password',
            );
          }
          await tester.pumpAndSettle();
          await _tap(tester, find.text('保存修改'));
          await _tap(tester, find.text('保存并连接'));
          expect(
            client.unversionedStartId,
            creating ? 'created-config' : 'demo-config',
          );
          expect(client.startVersion, isNull);
        } finally {
          await tester.pumpWidget(const SizedBox.shrink());
          await controller.close();
          controller.dispose();
          client.dispose();
        }
      },
    );
  }

  for (final changedAfterCommit in [false, true]) {
    testWidgets(
      changedAfterCommit
          ? 'readback preserves the password draft after the receipt version changes'
          : 'a committed create with a failed refresh retains the returned readback target',
      (tester) async {
        final client = _OverrideClient()
          ..exists = false
          ..document = null
          ..failRefreshAfterCreate = true;
        final controller = GuiController(
          bootstrapper: OfflineDemoBootstrap(),
          connector: (_) async => client,
          pollDelay: const Duration(days: 1),
          reconnectDelay: const Duration(days: 1),
        );
        await controller.start();
        try {
          await tester.pumpWidget(
            MaterialApp(home: SidraviaShell(controller: controller)),
          );
          await tester.pumpAndSettle();
          await _openConfiguration(tester);
          await tester.enterText(find.byType(TextField).first, 'student01');
          await tester.enterText(
            find.byType(TextField).last,
            'synthetic-password',
          );
          await _openOverride(tester);
          await tester.enterText(find.byType(TextField), changed);
          await _finishAndSave(tester);
          expect(client.exists, isTrue);
          expect(find.textContaining('配置已保存，但刷新失败'), findsOneWidget);
          if (changedAfterCommit) client._version = 'newer-version';
          await controller.start();
          await tester.pumpAndSettle();
          await _tap(tester, find.text('核对已保存的配置'));
          expect(client.readBackId, 'created-config');
          if (changedAfterCommit) {
            expect(find.textContaining('无法核对已提交的密码'), findsOneWidget);
            expect(find.textContaining('已核对保存内容'), findsNothing);
            expect(
              tester
                  .widget<TextField>(find.byType(TextField).last)
                  .controller
                  ?.text,
              'synthetic-password',
            );
          } else {
            expect(find.textContaining('已核对保存内容'), findsOneWidget);
          }
          expect(client.startVersion, isNull);
        } finally {
          await tester.pumpWidget(const SizedBox.shrink());
          await controller.close();
          controller.dispose();
          client.dispose();
        }
      },
    );
  }
}
