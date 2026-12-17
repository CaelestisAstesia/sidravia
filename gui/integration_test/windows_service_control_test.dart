import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:sidravia_gui/app/sidravia_app.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/main.dart' as production;

// Standalone target for the disposable, already-authorized hosted MSI runner.
// No test endpoint or management implementation is injected into the app.
void main() {
  final path = Platform.environment['SIDRAVIA_TEST_SERVICE_REPORT'];
  if (!Platform.isWindows ||
      Platform.environment['SIDRAVIA_TEST_MACHINE_SERVICE'] != '1' ||
      Platform.environment.containsKey('SIDRAVIA_NAMESPACE') ||
      path == null ||
      !File(path).isAbsolute ||
      File(path).existsSync()) {
    exit(2);
  }
  final report = File(path);
  final binding = IntegrationTestWidgetsFlutterBinding.ensureInitialized();
  var stage = 'launch';
  testWidgets('installed machine service control', (tester) async {
    Future<void> until(bool Function() ready) async {
      final clock = Stopwatch()..start();
      while (!ready()) {
        if (clock.elapsed > const Duration(seconds: 55)) fail(stage);
        await tester.pump(const Duration(milliseconds: 50));
      }
      await tester.pump();
    }

    Future<void> click(Finder item) async {
      await until(() {
        if (item.evaluate().length != 1) return false;
        final target = tester.widget(item);
        return target is! OutlinedButton || target.enabled;
      });
      await tester.ensureVisible(item);
      await tester.pump(const Duration(milliseconds: 350));
      await tester.tap(item);
      await tester.pump();
    }

    try {
      await production.main(['--start-visible']);
      await tester.pump();
      final c = tester.widget<SidraviaApp>(find.byType(SidraviaApp)).controller;
      bool connected() =>
          !c.busy &&
          c.failure == null &&
          c.snapshot?.daemon.mode == 'windows_service' &&
          c.snapshot?.network != null &&
          !c.canRestartCore;
      Future<WindowsServiceBootstrap> observe() async {
        final identity = (await c.bootstrapper.bootstrap()).value;
        expect(identity, isA<WindowsServiceBootstrap>());
        return identity as WindowsServiceBootstrap;
      }

      stage = 'initial';
      await until(connected);
      final initial = await observe();
      expect(c.snapshot?.daemon.pid, initial.daemonPid);
      stage = 'settings';
      await click(find.byTooltip('设置'));
      final stop = find.widgetWithText(OutlinedButton, '停止后台');
      final start = find.widgetWithText(OutlinedButton, '启动后台');
      await until(() => stop.evaluate().isNotEmpty);
      expect(find.text('后台管理方式'), findsNothing);
      expect(find.text('自动启动'), findsNothing);
      stage = 'stop';
      await click(stop);
      await click(find.text('确认'));
      await until(
        () =>
            !c.busy &&
            start.evaluate().isNotEmpty &&
            c.connectionPresentation.statusTitle == '后台已停止',
      );
      expect((await c.bootstrapper.bootstrap()).isSuccess, isFalse);
      stage = 'start';
      await click(start);
      await until(() => connected() && stop.evaluate().isNotEmpty);
      final current = await observe();
      expect(current.serviceGeneration, isNot(initial.serviceGeneration));
      expect(c.snapshot?.daemon.pid, current.daemonPid);
      stage = 'close';
      await c.close();
      await tester.pumpWidget(const SizedBox.shrink());
      expect(tester.takeException(), isNull);
      expect(binding.failureMethodsDetails, isEmpty);
      await report.create(exclusive: true);
      await report.writeAsString(
        jsonEncode({
          'schema': 1,
          'initialPid': initial.daemonPid,
          'stopped': true,
          'started': true,
          'finalPid': current.daemonPid,
          'businessConnected': true,
        }),
        flush: true,
      );
      exit(0);
    } on Object {
      try {
        final marker = File('${report.path}.stage');
        await marker.create(exclusive: true);
        await marker.writeAsString(stage, flush: true);
      } on FileSystemException {
        // Preserve failure even when the private report path is unavailable.
      }
      stderr.writeln('service_control_failed stage=$stage');
      exit(1);
    }
  }, timeout: const Timeout(Duration(minutes: 4)));
}
