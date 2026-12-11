// Windows Runner-only probe. The application, controller and native window are
// its normal implementations; only the bootstrapper and connection are injected.
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:sidravia_gui/app/sidravia_app.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/platform/ipc/windows_pipe_probe.dart';
import 'package:sidravia_gui/window/sidravia_window_frame.dart';

Future<void> main() async {
  if (!Platform.isWindows) exit(2);
  final runner = File(Platform.resolvedExecutable).parent;
  final resultPath =
      '${runner.parent.path}${Platform.pathSeparator}client'
      '${Platform.pathSeparator}runner.json';
  final result = <String, Object>{
    'runnerPid': pid,
    'windowStarted': false,
    'stage': 'dart_started',
  };
  final evidence = File(resultPath);
  evidence.writeAsStringSync(jsonEncode(result), flush: true);
  void trace(String value) {
    result['lastTransportStage'] = value;
    evidence.writeAsStringSync(jsonEncode(result), flush: true);
  }

  WidgetsFlutterBinding.ensureInitialized();

  final expected = int.parse(
    await File('${runner.path}${Platform.pathSeparator}expected-pid.txt')
        .readAsString(),
  );
  final controller = GuiController(
    bootstrapper: _IsolatedServiceBootstrap(expected),
    connector: (_) => connectWindowsPipeProbe(trace: trace),
  );
  try {
    runApp(SidraviaApp(controller: controller));
    await WidgetsBinding.instance.endOfFrame.timeout(
      const Duration(seconds: 6),
    );
    final window = await SidraviaWindowCommands.diagnostics();
    final owner = await const MethodChannel('sidravia/desktop')
        .invokeMapMethod<String, Object?>('getOwnerIdentity');
    final width = window['clientLogicalWidth'];
    if (owner?['pid'] != pid || width is! num || width <= 0) {
      throw StateError('native_window_unavailable');
    }
    result['windowStarted'] = true;
    result['stage'] = 'window_created';
    evidence.writeAsStringSync(jsonEncode(result), flush: true);
    // SidraviaApp starts its own controller. Observe that connection instead
    // of asking start() to reopen a connection that already reached ready.
    result['stage'] = 'awaiting_app_subscription';
    evidence.writeAsStringSync(jsonEncode(result), flush: true);
    await _until(() {
      final snapshot = controller.snapshot;
      return controller.state == GuiConnectionState.ready &&
          snapshot?.daemon.pid == expected &&
          snapshot?.daemon.mode == 'windows_service' &&
          snapshot?.network?.revision == BigInt.two;
    });
    result['daemonPid'] = expected;
    result['networkRevision'] = 2;
    result['stage'] = 'subscription_visible';
    evidence.writeAsStringSync(jsonEncode(result), flush: true);
    await controller.close().timeout(const Duration(seconds: 4));
    result['stage'] = 'ipc_drained';
    evidence.writeAsStringSync(jsonEncode(result), flush: true);
    await SidraviaWindowCommands.close();
    // Native WM_CLOSE should destroy the Runner and terminate this isolate.
    await Future<void>.delayed(const Duration(seconds: 3));
    exit(1);
  } on Object {
    result['failure'] = controller.failure?.code ?? 'runner_probe_failed';
    result['controllerState'] = controller.state.name;
    evidence.writeAsStringSync(jsonEncode(result), flush: true);
    try {
      await controller.close().timeout(const Duration(seconds: 2));
    } on Object {
      // Retain the previously recorded failure phase.
    }
    exit(1);
  }
}

class _IsolatedServiceBootstrap implements GuiBootstrapper {
  const _IsolatedServiceBootstrap(this.pid);

  final int pid;

  @override
  Future<GuiBootstrapResult> bootstrap() async => GuiBootstrapResult.success(
    GuiBootstrap(
      endpoint: Uri(scheme: 'windows-pipe'),
      token: '',
      productVersion: '0.8.0-probe',
      buildId: 'windows-pipe-ctl-probe',
      daemonPid: pid,
      mode: 'windows_service',
    ),
  );
}

Future<void> _until(bool Function() condition) async {
  final deadline = DateTime.now().add(const Duration(seconds: 6));
  while (!condition()) {
    if (DateTime.now().isAfter(deadline)) {
      throw StateError('state_subscription_timeout');
    }
    await Future<void>.delayed(const Duration(milliseconds: 20));
  }
}
