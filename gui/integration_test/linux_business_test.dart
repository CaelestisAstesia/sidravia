import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:sidravia_gui/main.dart' as production;
import 'package:sidravia_gui/app/sidravia_app.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';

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
    final ctl = '${File(Platform.resolvedExecutable).parent.path}/sidraviactl';
    Future<ProcessResult> runCtl(
      List<String> args, {
      int exitCode = 0,
      String? namespaceOverride,
      String? executable,
    }) async {
      final result = await Process.run(
        executable ?? ctl,
        args,
        environment: namespaceOverride == null
            ? null
            : {'SIDRAVIA_NAMESPACE': namespaceOverride},
      ).timeout(const Duration(seconds: 10));
      expect(result.exitCode, exitCode, reason: '$args: ${result.stderr}');
      return result;
    }

    await tester.runAsync(() async {
      await runCtl(['profile', 'list'], exitCode: 1);
      expect(runtime.existsSync(), isFalse);
    });
    await production.main(['--skip-auto-login', '--start-visible']);
    await tester.pump();
    final app = tester.widget<SidraviaApp>(find.byType(SidraviaApp));
    final c = app.controller;
    try {
      await waitNative(
        tester,
        () => c.state != GuiConnectionState.bootstrapping && !c.busy,
      );
      expect(c.state, GuiConnectionState.ready);
      expect(c.snapshot!.profiles.single.id, 'linux-loopback');
      expect(c.snapshot!.configurations, isEmpty);
      expect(
        await c.createConfiguration(
          institutionProfileId: 'linux-loopback',
          username: 'fictional-business',
          password: 'fictional-only',
        ),
        isTrue,
      );
      final id = c.snapshot!.configurations.single.id;
      expect(await c.startConfiguration(id), isTrue);
      await waitNative(
        tester,
        () =>
            c.snapshot!.sessions.single.state == SessionState.authenticated &&
            c.business.snapshot?.messages.isNotEmpty == true,
      );
      final first = c.business.snapshot!;
      expect(first.current, isTrue);
      expect(first.statistics!.trafficBytes, 126418944);
      expect(first.statistics!.balanceCents, 12345);
      expect(first.messages.single.text, 'Synthetic server notice');
      await tester.pump();
      expect(find.text('余额 ·'), findsOneWidget);
      expect(find.text('123.45\u00a0元'), findsOneWidget);
      expect(find.text('Synthetic server notice'), findsOneWidget);
      expect(await c.restartSession(c.snapshot!.sessions.single.id), isTrue);
      await waitNative(
        tester,
        () =>
            c.business.snapshot != null &&
            c.business.snapshot!.runGeneration > first.runGeneration &&
            c.business.snapshot!.messages.isNotEmpty,
      );
      expect(
        c.business.snapshot!.messages.single.text,
        'Synthetic server notice',
      );
      final sessionId = c.snapshot!.sessions.single.id;
      final daemonPid = c.snapshot!.daemon.pid;
      final guiGeneration = c.connectionGeneration;
      Process? watch;
      Future<String>? watchErrors;
      StreamIterator<String>? lines;
      try {
        await tester.runAsync(() async {
          for (final query in <(List<String>, String)>[
            (['profile', 'list'], 'linux-loopback'),
            (['config', 'list'], id),
            (['config', 'show', id], 'fictional-business'),
            (['auth', 'list'], sessionId),
            (['auth', 'status', sessionId], sessionId),
            (['auth', 'business', sessionId], 'Synthetic server notice'),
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
            File(
              runtime.path.replaceFirst('/$namespace/', '/$namespace-other/'),
            ).existsSync(),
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
            final result = await runCtl(
              query,
              exitCode: 1,
              executable: otherCtl,
            );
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
          expect(
            File(summary).readAsStringSync(),
            isNot(contains('fictional-business')),
          );
          expect(File(full).readAsStringSync(), contains('fictional-business'));
          for (final operation in ['start', 'stop', 'restart']) {
            final denied = await runCtl(['daemon', operation], exitCode: 1);
            expect(denied.stderr, contains('守护进程正在由另一种模式使用'));
          }
          await runCtl([
            'config',
            'update',
            id,
            '--name',
            'rejected',
          ], exitCode: 1);
          await runCtl(['auth', 'stop', sessionId], exitCode: 1);
          final process = await Process.start(ctl, ['auth', 'watch']);
          watch = process;
          watchErrors = process.stderr.transform(utf8.decoder).join();
          final output = StreamIterator(
            process.stdout
                .transform(utf8.decoder)
                .transform(const LineSplitter()),
          );
          lines = output;
          await expectWatchLine(output, '当前 Session 状态（1）');
          expect(daemonPid, jsonDecode(runtime.readAsStringSync())['pid']);
        });

        expect(await c.stopSession(sessionId), isTrue);
        await tester.runAsync(() async {
          await expectWatchLine(lines!, '意图：suspend_authentication');
          expect(watch!.kill(ProcessSignal.sigint), isTrue);
          expect(await watch!.exitCode.timeout(const Duration(seconds: 5)), 0);
          expect(await watchErrors, isEmpty);
        });
      } finally {
        await tester.runAsync(() async {
          watch?.kill(ProcessSignal.sigkill);
          await lines?.cancel();
          await watch?.exitCode.timeout(const Duration(seconds: 5));
        });
      }
      expect(c.state, GuiConnectionState.ready);
      expect(c.connectionGeneration, guiGeneration);
      expect(c.snapshot!.daemon.mode, 'desktop');
      expect(c.snapshot!.daemon.desktopOwnerPid, pid);
      expect(c.snapshot!.daemon.pid, daemonPid);
      expect(jsonDecode(runtime.readAsStringSync())['pid'], daemonPid);
      expect((await c.readConfigurationOverride(id))?.configuration.id, id);
      await waitNative(tester, () => c.business.snapshot?.current == false);
      expect(c.business.snapshot!.statistics!.balanceCents, 12345);
      expect(await c.exitAndDisconnect(), isTrue);
      await waitNative(
        tester,
        () => !runtime.existsSync() && !linuxProcessRunning(daemonPid),
      );
      File('${root.path}/ctl-desktop-observation-confirmed.json')
          .writeAsStringSync(
            jsonEncode({
              'guiPid': pid,
              'guiConnectionGeneration': guiGeneration,
              'daemonPid': daemonPid,
              'mode': 'desktop',
              'readOnlyQueriesAndDiagnostics': true,
              'differentInstallationRejected': true,
              'differentNamespaceRejected': true,
              'mutationCommandsRejected': true,
              'watchInitialState': true,
              'watchReceivedGuiStopEvent': true,
              'watchSigintExitCode': 0,
              'guiReadAfterWatchExit': true,
              'normalGuiShutdownStoppedDaemon': true,
            }),
          );
      File('${root.path}/business-ui-confirmed').writeAsStringSync(
        'login statistics and verified text rendered; new Run isolated; stop retained',
      );
    } finally {
      await c.close();
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pump();
    }
  });
}

Future<void> waitNative(WidgetTester tester, bool Function() condition) async {
  await tester.runAsync(() async {
    final end = DateTime.now().add(const Duration(seconds: 20));
    while (!condition()) {
      if (DateTime.now().isAfter(end)) fail('business chain deadline');
      await Future<void>.delayed(const Duration(milliseconds: 25));
    }
  });
}

Future<void> expectWatchLine(StreamIterator<String> output, String text) async {
  Future<void> findLine() async {
    while (await output.moveNext()) {
      if (output.current.contains(text)) return;
    }
    fail('CTL watch ended before emitting "$text"');
  }

  await findLine().timeout(const Duration(seconds: 8));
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
