import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:sidravia_gui/main.dart' as production;
import 'package:sidravia_gui/app/sidravia_app.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/preferences/gui_settings.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

const _account = 'fictional-business';
const _password = 'fictional-only';
const _otherAccount = 'fictional-secondary';
const _notice = 'Synthetic server notice';
const _amount = '123.45\u00a0元';
const _connect = '开始连接';
const _disconnect = '断开连接';

void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  testWidgets('synthetic business travels UDP Run Session IPC GUI', (
    tester,
  ) async {
    final namespace = Platform.environment['SIDRAVIA_NAMESPACE']!;
    final root = Directory(Platform.environment['SIDRAVIA_GUI_FIXTURE']!);
    expect(File('${root.path}/fixture-owner').readAsStringSync(), namespace);
    expect(Platform.environment['SIDRAVIA_GUI_BUSINESS_FIXTURE'], '1');
    final runtime = File(
      '${Platform.environment['XDG_CONFIG_HOME']}/Sidravia/namespaces/$namespace/runtime.json',
    );
    final clock = Stopwatch()..start();
    final progress = File('${root.path}/business-progress.jsonl');
    void stage(String name) => progress.writeAsStringSync(
      '${jsonEncode({'stage': name, 'elapsedMs': clock.elapsedMilliseconds})}\n',
      mode: FileMode.append,
      flush: true,
    );
    final ctl = '${File(Platform.resolvedExecutable).parent.path}/sidraviactl';
    Future<ProcessResult> runCtl(
      List<String> args, {
      int exitCode = 0,
      String? namespaceOverride,
      String? executable,
    }) async {
      final process = await Process.start(
        executable ?? ctl,
        args,
        environment: {
          'NO_COLOR': '1',
          'SIDRAVIA_NAMESPACE': ?namespaceOverride,
        },
      );
      final output = process.stdout.transform(utf8.decoder).join();
      final errors = process.stderr.transform(utf8.decoder).join();
      try {
        final (code, stdout, stderr) = await (
          process.exitCode,
          output,
          errors,
        ).wait.timeout(const Duration(seconds: 10));
        expect(code, exitCode, reason: 'CTL ${args.take(2).join(' ')}');
        return ProcessResult(process.pid, code, stdout, stderr);
      } on TimeoutException {
        process.kill(ProcessSignal.sigkill);
        await process.exitCode.timeout(const Duration(seconds: 5));
        rethrow;
      }
    }

    stage('bootstrap');
    await runCtl(['profile', 'list'], exitCode: 1);
    expect(runtime.existsSync(), isFalse);
    File('${runtime.parent.path}/gui-settings.json').writeAsStringSync(
      encodeGuiSettings(
        const GuiSettings(closeBehavior: GuiCloseBehavior.exit),
      ),
    );
    final missingCtl = File(ctl);
    final parkedCtl = '${root.path}/sidraviactl-parked';
    expect(File(parkedCtl).existsSync(), isFalse);
    missingCtl.renameSync(parkedCtl);
    late final GuiController c;
    try {
      await production.main(['--skip-auto-login', '--start-visible']);
      await tester.pump();
      c = tester.widget<SidraviaApp>(find.byType(SidraviaApp)).controller;
      await waitNative(
        tester,
        'bootstrap without sibling CTL',
        () => c.state == GuiConnectionState.ready,
      );
      expect(missingCtl.existsSync(), isFalse);
    } finally {
      File(parkedCtl).renameSync(ctl);
    }
    final peer = File('${root.path}/business-packets.json');
    Map<String, int> packets() =>
        (jsonDecode(peer.readAsStringSync()) as Map<String, dynamic>).cast();
    String? lastCtlState;
    void recordObservation() {
      final observation = File('${root.path}/business-observation.json');
      final pending = File('${observation.path}.tmp');
      pending.writeAsStringSync(
        jsonEncode({
          'guiConnection': c.state.name,
          'guiSession': c.snapshot?.sessions.singleOrNull?.state.wireValue,
          'ctlSession': lastCtlState,
          'businessCurrent': c.business.snapshot?.current,
          'balanceVisible': find
              .text(_amount)
              .hitTestable()
              .evaluate()
              .isNotEmpty,
          'noticeVisible': find
              .text(_notice)
              .hitTestable()
              .evaluate()
              .isNotEmpty,
        }),
      );
      pending.renameSync(observation.path);
    }

    Future<void> expectDaemonState(String sessionId, String state) async {
      final sessions = (await runCtl(['auth', 'list'])).stdout as String;
      expect(sessions, contains('会话（1）'));
      expect(sessions, contains('- $sessionId |'));
      final status =
          (await runCtl(['auth', 'status', sessionId])).stdout as String;
      expect(
        status.split('\n').singleWhere((line) => line.startsWith('状态：')),
        endsWith('（$state）'),
      );
      expect(status, contains('账号：$_account'));
      lastCtlState = state;
      recordObservation();
    }

    Finder homeAction(String label) => find.descendant(
      of: find.byKey(const ValueKey('home-actions')),
      matching: find.ancestor(
        of: find.text(label),
        matching: find.byWidgetPredicate(
          (widget) => widget is ButtonStyleButton,
        ),
      ),
    );

    Future<void> expectConnected(int previousLogins) async {
      await waitNative(
        tester,
        'authenticated session, business data and UDP keepalive',
        () =>
            c.snapshot!.sessions.singleOrNull?.state ==
                SessionState.authenticated &&
            c.business.snapshot?.messages.isNotEmpty == true &&
            packets()['login']! > previousLogins,
      );
      expect(c.business.snapshot!.current, isTrue);
      expect(c.business.snapshot!.statistics!.trafficBytes, 126418944);
      expect(c.business.snapshot!.statistics!.balanceCents, 12345);
      await expectDaemonState(c.snapshot!.sessions.single.id, 'authenticated');
      await waitNative(
        tester,
        'connected widgets rendered',
        () =>
            find.text('已连接').hitTestable().evaluate().length == 1 &&
            find.text(_amount).hitTestable().evaluate().length == 1 &&
            find.text(_notice).hitTestable().evaluate().length == 1,
      );
    }

    Future<void> expectDisconnected(
      String sessionId,
      int previousLogouts,
    ) async {
      await waitNative(
        tester,
        'suspended session and UDP logout',
        () =>
            c.snapshot!.sessions.singleOrNull?.state ==
                SessionState.suspended &&
            c.business.snapshot?.current == false &&
            packets()['logout']! > previousLogouts,
      );
      expect(c.snapshot!.sessions.single.id, sessionId);
      await expectDaemonState(sessionId, 'suspended');
      await waitNative(
        tester,
        'disconnected widgets rendered',
        () =>
            find.text('未连接').hitTestable().evaluate().length == 1 &&
            homeAction(_connect).hitTestable().evaluate().length == 1,
      );
      expect(c.business.snapshot!.statistics!.balanceCents, 12345);
    }

    try {
      await waitNative(
        tester,
        'empty app ready',
        () => c.state != GuiConnectionState.bootstrapping && !c.busy,
      );
      expect(c.state, GuiConnectionState.ready);
      expect(c.snapshot!.profiles.single.id, 'linux-loopback');
      expect(c.snapshot!.configurations, isEmpty);
      expect(c.snapshot!.sessions, isEmpty);
      expect((await runCtl(['auth', 'list'])).stdout, contains('没有 Session'));
      expect(packets().values, everyElement(0));

      recordObservation();
      stage('form');
      await tapControl(
        tester,
        find.byKey(const ValueKey('home-configuration-button')),
      );
      await fillCredential(tester, '账号', _account);
      await fillCredential(tester, '密码', _password);
      final storage = find.byKey(const ValueKey('password-storage-switch'));
      expect(tester.widget<DesignSwitch>(storage).value, isTrue);
      expect(find.text('系统密钥环'), findsOneWidget);
      await tapControl(tester, storage);
      expect(tester.widget<DesignSwitch>(storage).value, isFalse);
      expect(find.text('本地明文'), findsOneWidget);
      expect(c.snapshot!.configurations, isEmpty);
      await tapControl(tester, find.widgetWithText(FilledButton, '保存修改'));
      await tapControl(tester, find.widgetWithText(TextButton, '保存'));
      await waitNative(
        tester,
        'saved account and home action',
        () =>
            c.snapshot!.configurations.length == 1 &&
            homeAction(_connect).hitTestable().evaluate().length == 1,
      );
      final id = c.snapshot!.configurations.single.id;
      expect(
        c.snapshot!.configurations.single.passwordStorage,
        ConfigurationPasswordStorage.plaintext,
      );
      expect(c.snapshot!.sessions, isEmpty);
      expect(packets().values, everyElement(0));
      final saved = (await runCtl(['config', 'show', id])).stdout;
      expect(saved, contains('账号：$_account'));
      expect(saved, contains('凭据：已保存'));
      expect((await runCtl(['auth', 'list'])).stdout, contains('没有 Session'));

      stage('first-connect');
      await tapControl(tester, homeAction(_connect));
      await expectConnected(0);
      expect(packets()['keepalive'], greaterThan(0));
      expect(packets()['logout'], 0);
      final firstRun = c.business.snapshot!.runGeneration;
      final sessionId = c.snapshot!.sessions.single.id;
      expect(c.snapshot!.sessions.single.configurationId, id);

      stage('first-disconnect');
      await tapControl(tester, homeAction(_disconnect));
      await expectDisconnected(sessionId, 0);

      stage('reconnect');
      final beforeReconnect = packets();
      await tapControl(tester, homeAction(_connect));
      await expectConnected(beforeReconnect['login']!);
      expect(
        packets()['keepalive'],
        greaterThan(beforeReconnect['keepalive']!),
      );
      expect(c.business.snapshot!.runGeneration, greaterThan(firstRun));
      expect(c.snapshot!.sessions.single.id, sessionId);
      stage('ctl-observation');
      final daemonPid = c.snapshot!.daemon.pid;
      final guiGeneration = c.connectionGeneration;
      Process? watch;
      Future<String>? watchErrors;
      StreamIterator<String>? lines;
      try {
        for (final query in <(List<String>, String)>[
          (['profile', 'list'], 'linux-loopback'),
          (['config', 'list'], id),
          (['config', 'show', id], _account),
          (['auth', 'list'], sessionId),
          (['auth', 'status', sessionId], sessionId),
          (['auth', 'business', sessionId], _notice),
          (['daemon', 'status'], 'desktop'),
        ]) {
          expect((await runCtl(query.$1)).stdout, contains(query.$2));
        }
        await runCtl(['network', 'interfaces']);
        await runCtl(
          ['profile', 'list'],
          exitCode: 1,
          namespaceOverride: '$namespace-other',
        );
        expect(
          File(runtime.path.replaceFirst('/$namespace/', '/$namespace-other/'))
              .existsSync(),
          isFalse,
        );
        final other = Directory('${root.path}/other-installation')
          ..createSync();
        final otherCtl = '${other.path}/sidraviactl';
        await File(ctl).copy(otherCtl);
        await File('${File(ctl).parent.path}/sidravia.layout')
            .copy('${other.path}/sidravia.layout');
        for (final query in [
          ['profile', 'list'],
          ['auth', 'watch'],
        ]) {
          final result = await runCtl(query, exitCode: 1, executable: otherCtl);
          expect(result.stderr, contains('当前桌面后台来自另一安装目录'));
          expect(result.stdout, isEmpty);
        }
        await runCtl([
          'diagnostics',
          'export',
          '--full',
          '--output',
          '${other.path}/full.json',
        ], executable: otherCtl);
        final summary = '${root.path}/ctl-summary.json';
        final full = '${root.path}/ctl-full.json';
        await runCtl(['diagnostics', 'export', '--output', summary]);
        await runCtl(['diagnostics', 'export', '--full', '--output', full]);
        expect(jsonDecode(File(summary).readAsStringSync()), isA<Map>());
        expect(File(summary).readAsStringSync(), isNot(contains(_account)));
        expect(File(full).readAsStringSync(), contains(_account));
        final process = await Process.start(ctl, ['auth', 'watch']);
        watch = process;
        watchErrors = process.stderr.transform(utf8.decoder).join();
        final output = StreamIterator(
          process.stdout
              .transform(utf8.decoder)
              .transform(const LineSplitter()),
        );
        lines = output;
        await expectWatchLines(output, [
          '当前 Session 状态（1）',
          '会话：$sessionId',
          '意图：maintain_authentication',
        ]);
        expect(daemonPid, jsonDecode(runtime.readAsStringSync())['pid']);

        stage('second-disconnect');
        final beforeDisconnect = packets();
        await tapControl(tester, homeAction(_disconnect));
        await expectDisconnected(sessionId, beforeDisconnect['logout']!);
        await expectWatchLines(output, [
          '会话：$sessionId',
          '意图：suspend_authentication',
        ]);
        expect(process.kill(ProcessSignal.sigint), isTrue);
        expect(await process.exitCode.timeout(const Duration(seconds: 5)), 0);
        expect(await watchErrors, isEmpty);
      } finally {
        watch?.kill(ProcessSignal.sigkill);
        await lines?.cancel();
        await watch?.exitCode.timeout(const Duration(seconds: 5));
      }
      expect(c.state, GuiConnectionState.ready);
      expect(c.connectionGeneration, guiGeneration);
      expect(c.snapshot!.daemon.mode, 'desktop');
      expect(c.snapshot!.daemon.desktopOwnerPid, pid);
      expect(c.snapshot!.daemon.pid, daemonPid);
      expect(jsonDecode(runtime.readAsStringSync())['pid'], daemonPid);
      expect((await c.readConfigurationOverride(id))?.configuration.id, id);
      stage('multi-config-form');
      await tapControl(tester, find.byTooltip('设置'));
      await tapControl(tester, find.widgetWithText(DesignRow, '连接配置'));
      await tapControl(tester, find.byTooltip('添加配置'));
      await fillCredential(tester, '账号', _otherAccount);
      await fillCredential(tester, '密码', _password);
      await tapControl(tester, storage);
      expect(find.text('本地明文'), findsOneWidget);
      await tapControl(tester, find.widgetWithText(FilledButton, '保存修改'));
      await tapControl(tester, find.widgetWithText(TextButton, '保存'));
      await waitNative(
        tester,
        'second configuration saved',
        () => c.snapshot!.configurations.length == 2,
      );
      expect(c.capabilities.selectedConfiguration?.id, id);
      final otherId = c.snapshot!.configurations
          .singleWhere((config) => config.username == _otherAccount)
          .id;
      await tapControl(
        tester,
        find.descendant(
          of: find.byKey(ValueKey('configuration-$otherId')),
          matching: find.byType(DesignRow),
        ),
      );
      await waitNative(
        tester,
        'second configuration selected without starting',
        () => c.capabilities.selectedConfiguration?.id == otherId,
      );
      expect(c.capabilities.activeSessions, isEmpty);
      await tapControl(tester, find.byTooltip('返回'));
      await tapControl(tester, find.byTooltip('返回'));
      final activeCounts = <int>[];
      void observeAdmission() =>
          activeCounts.add(c.capabilities.activeSessions.length);
      c.addListener(observeAdmission);

      Future<SessionSummary> connectSelected(
        String username,
        String targetId,
      ) async {
        final logins = packets()['login']!;
        await waitNative(
          tester,
          'selection ready',
          () =>
              c.connectionPresentation.primaryEnabled &&
              homeAction('选择配置').evaluate().length == 1,
        );
        await tapControl(tester, homeAction('选择配置'));
        final confirm = find.widgetWithText(FilledButton, '连接');
        expect(tester.widget<FilledButton>(confirm).onPressed, isNull);
        await tapControl(tester, find.widgetWithText(DesignRow, username));
        expect(packets()['login'], logins);
        await tapControl(tester, confirm);
        await waitNative(tester, 'selected configuration authenticated', () {
          final session = c.capabilities.activeSessions.singleOrNull;
          return session?.configurationId == targetId &&
              session?.state == SessionState.authenticated &&
              packets()['login']! > logins;
        });
        final session = c.capabilities.activeSessions.single;
        expect(session.accountName, username);
        expect(find.text(username).hitTestable(), findsOneWidget);
        expect(homeAction('选择配置'), findsNothing);
        return session;
      }

      missingCtl.renameSync(parkedCtl);
      late final SessionSummary otherSession;
      try {
        stage('multi-connect-other');
        otherSession = await connectSelected(_otherAccount, otherId);
        expect(
          c.snapshot!.sessions.singleWhere((s) => s.id == sessionId).state,
          SessionState.suspended,
        );
        stage('ordinary-automation-controls');
        final loginsBeforeSelection = packets()['login']!;
        final logoutsBeforeSelection = packets()['logout']!;
        await tapControl(tester, find.byTooltip('设置'));
        final loginSwitch = find.byKey(const ValueKey('auto-login-switch'));
        final reconnectSwitch = find.byKey(
          const ValueKey('auto-reconnect-switch'),
        );
        await tapControl(tester, loginSwitch);
        await waitNative(
          tester,
          'global login enabled',
          () => c.capabilities.ordinaryAutomation?.autoLogin == true,
        );
        await tapControl(tester, reconnectSwitch);
        await waitNative(
          tester,
          'global reconnect disabled',
          () => c.capabilities.ordinaryAutomation?.autoReconnect == false,
        );
        await tapControl(tester, find.widgetWithText(DesignRow, '连接配置'));
        await tapControl(
          tester,
          find.descendant(
            of: find.byKey(ValueKey('configuration-$id')),
            matching: find.byType(DesignRow),
          ),
        );
        await waitNative(
          tester,
          'ordinary target switched',
          () => c.capabilities.selectedConfiguration?.id == id,
        );
        expect(c.capabilities.activeSessions.single.id, otherSession.id);
        expect(packets()['login'], loginsBeforeSelection);
        expect(packets()['logout'], logoutsBeforeSelection);
        await tapControl(tester, find.byTooltip('返回'));
        await tapControl(tester, loginSwitch);
        await waitNative(
          tester,
          'global login disabled',
          () => c.capabilities.ordinaryAutomation?.autoLogin == false,
        );
        await tapControl(tester, reconnectSwitch);
        await waitNative(
          tester,
          'global reconnect enabled',
          () => c.capabilities.ordinaryAutomation?.autoReconnect == true,
        );
        await tapControl(tester, find.byTooltip('返回'));
        final logouts = packets()['logout']!;
        await tapControl(tester, homeAction(_disconnect));
        await waitNative(
          tester,
          'second account stopped before switching',
          () =>
              c.capabilities.activeSessions.isEmpty &&
              packets()['logout']! > logouts,
        );
        stage('multi-connect-original');
        final original = await connectSelected(_account, id);
        expect(original.id, sessionId);
        expect(
          c.snapshot!.sessions
              .singleWhere((s) => s.id == otherSession.id)
              .state,
          SessionState.suspended,
        );
        expect(missingCtl.existsSync(), isFalse);
        expect(activeCounts, containsAll([0, 1]));
        expect(activeCounts, everyElement(inInclusiveRange(0, 1)));
      } finally {
        c.removeListener(observeAdmission);
        File(parkedCtl).renameSync(ctl);
      }
      expect((await runCtl(['auth', 'list'])).stdout, contains('会话（2）'));
      final originalStatus = (await runCtl(['auth', 'status', sessionId]))
          .stdout;
      final otherStatus = (await runCtl(['auth', 'status', otherSession.id]))
          .stdout;
      expect(originalStatus, contains('（authenticated）'));
      expect(otherStatus, contains('（suspended）'));
      stage('ordinary-catalog-edit-delete');
      final loginBeforeEdit = packets()['login']!;
      final logoutBeforeEdit = packets()['logout']!;
      const otherLabel = '备用连接';
      await tapControl(tester, find.byTooltip('设置'));
      final autoLogin = find.byKey(const ValueKey('auto-login-switch'));
      await tapControl(tester, autoLogin);
      await waitNative(
        tester,
        'ordinary automatic login enabled before deleting the target',
        () => c.capabilities.ordinaryAutomation?.autoLogin == true,
      );
      await tapControl(tester, find.widgetWithText(DesignRow, '连接配置'));
      await tapControl(tester, find.byTooltip('编辑 $_otherAccount'));
      expect(find.text(_otherAccount), findsOneWidget);
      expect(find.text('已保存密码（明文）'), findsOneWidget);
      await tapControl(tester, find.text('更改'));
      expect(tester.widget<DesignSwitch>(storage).value, isTrue);
      expect(find.text('系统密钥环'), findsOneWidget);
      expect(
        c.snapshot!.configurations
            .singleWhere((row) => row.id == otherId)
            .passwordStorage,
        ConfigurationPasswordStorage.plaintext,
      );
      await fillCredential(tester, '配置名称', otherLabel);
      await tapControl(tester, find.widgetWithText(FilledButton, '保存修改'));
      await tapControl(tester, find.widgetWithText(TextButton, '保存'));
      final otherRow = find.byKey(ValueKey('configuration-$otherId'));
      await tapControl(
        tester,
        find.descendant(of: otherRow, matching: find.byType(DesignRow)),
      );
      await waitNative(tester, 'named second configuration selected', () {
        final selected = c.capabilities.selectedConfiguration;
        return selected?.id == otherId &&
            selected?.displayName == otherLabel &&
            selected?.passwordStorage == ConfigurationPasswordStorage.plaintext;
      });
      final versionBeforeCancel = c.capabilities.selectedConfiguration!.version;
      await tester.drag(otherRow, const Offset(-100, 0));
      final delete = find.byTooltip('删除 $otherLabel');
      await tapControl(tester, delete);
      expect(find.textContaining(_otherAccount), findsWidgets);
      await tapControl(tester, find.widgetWithText(TextButton, '取消'));
      expect(
        c.capabilities.selectedConfiguration?.version,
        versionBeforeCancel,
      );
      expect(c.snapshot!.configurations.length, 2);
      await tapControl(tester, delete);
      await tapControl(tester, find.widgetWithText(TextButton, '确认'));
      await waitNative(
        tester,
        'selected second configuration removed and ordinary target advanced',
        () =>
            c.snapshot!.configurations.length == 1 &&
            c.capabilities.selectedConfiguration?.id == id &&
            c.capabilities.ordinaryAutomation?.autoLogin == true &&
            c.snapshot!.sessions.every(
              (session) => session.configurationId != otherId,
            ),
      );
      expect(c.capabilities.activeSessions.single.id, sessionId);
      expect(packets()['login'], loginBeforeEdit);
      expect(packets()['logout'], logoutBeforeEdit);
      await tapControl(tester, find.byTooltip('返回'));
      await tapControl(tester, autoLogin);
      await waitNative(
        tester,
        'ordinary automatic login disabled again for fixture cleanup',
        () => c.capabilities.ordinaryAutomation?.autoLogin == false,
      );
      await tapControl(tester, find.byTooltip('返回'));
      final logouts = packets()['logout']!;
      await tapControl(tester, homeAction(_disconnect));
      await waitNative(
        tester,
        'all sessions stopped before window exit',
        () =>
            c.capabilities.activeSessions.isEmpty &&
            !c.busy &&
            packets()['logout']! > logouts,
      );

      recordObservation();
      stage('window-exit');
      // GTK quitting here would cut off flutter test's result handshake.
      // Forward every call except the final quit, after normal app shutdown.
      final messenger = tester.binding.defaultBinaryMessenger;
      const desktop = MethodChannel(desktopPresenceChannelName);
      const codec = StandardMethodCodec();
      var destroyRequested = false;
      messenger.setMockMessageHandler(desktop.name, (message) async {
        if (codec.decodeMethodCall(message).method != 'destroy') {
          return messenger.delegate.send(desktop.name, message);
        }
        destroyRequested = true;
        return codec.encodeSuccessEnvelope(null);
      });
      try {
        await tapControl(tester, find.byTooltip('关闭'));
        await waitNative(
          tester,
          'normal exit requested native destroy',
          () =>
              destroyRequested &&
              !runtime.existsSync() &&
              !linuxProcessRunning(daemonPid),
        );
      } finally {
        messenger.setMockMessageHandler(desktop.name, null);
      }
      stage('complete');
    } catch (_) {
      recordObservation();
      rethrow;
    } finally {
      await c.close();
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pump();
    }
  });
}

Future<void> waitNative(
  WidgetTester tester,
  String label,
  bool Function() condition,
) async {
  final clock = Stopwatch()..start();
  while (!condition()) {
    if (clock.elapsed >= const Duration(seconds: 20)) {
      fail('Business fixture deadline: $label');
    }
    await Future<void>.delayed(const Duration(milliseconds: 25));
    await tester.pump(const Duration(milliseconds: 25));
  }
}

Future<void> tapControl(WidgetTester tester, Finder control) async {
  // Route transitions can briefly leave an otherwise matching control covered.
  await waitNative(
    tester,
    'control is present: $control',
    () => control.evaluate().length == 1,
  );
  await tester.ensureVisible(control);
  final widget = tester.widget(control);
  if (widget is ButtonStyleButton) expect(widget.enabled, isTrue);
  if (widget is DesignRow) expect(widget.onTap != null, isTrue);
  await waitNative(
    tester,
    'control is reachable: $control',
    () => control.hitTestable().evaluate().length == 1,
  );
  await tester.tap(control, warnIfMissed: true);
  await tester.pump();
}

Future<void> fillCredential(
  WidgetTester tester,
  String label,
  String value,
) async {
  final field = find.descendant(
    of: find.byWidgetPredicate(
      (widget) => widget is DesignInputRow && widget.label == label,
    ),
    matching: find.byType(TextField),
  );
  await tapControl(tester, field);
  expect(tester.widget<TextField>(field).enabled, isTrue);
  await tester.enterText(field, value);
  await tester.pump();
}

Future<void> expectWatchLines(
  StreamIterator<String> output,
  List<String> expected,
) async {
  Future<void> findLines() async {
    var index = 0;
    while (await output.moveNext()) {
      if (!output.current.contains(expected[index])) continue;
      index++;
      if (index == expected.length) return;
    }
    fail('CTL watch ended before emitting all required lines');
  }

  await findLines().timeout(const Duration(seconds: 8));
}

// Runtime metadata removal can precede process exit or reaping.
bool linuxProcessRunning(int pid) {
  final stat = File('/proc/$pid/stat');
  try {
    final value = stat.readAsStringSync();
    final state = value[value.lastIndexOf(')') + 2];
    return state != 'Z' && state != 'X';
  } on FileSystemException {
    if (!stat.existsSync()) return false;
    rethrow;
  }
}
