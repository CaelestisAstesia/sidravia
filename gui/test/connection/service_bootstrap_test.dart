import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/bootstrap/android_ipc_connection.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';
import 'package:sidravia_gui/ipc/web_socket_ipc_client.dart';
import 'package:sidravia_gui/platform/ipc/unix_socket_ipc.dart';

final _document = {
  'schemaVersion': 1,
  'mode': 'windows_service',
  'buildId': 'build',
  'productVersion': '1.0.0',
  'daemonPid': 42,
  'serviceGeneration': 'a' * 64,
};

class _ServiceBootstrap implements GuiBootstrapper {
  @override
  Future<GuiBootstrapResult> bootstrap() async =>
      decodeGuiBootstrap(jsonEncode(_document), allowWindowsService: true);
}

class _Client implements SidraviaIpcClient, SidraviaStateClient {
  _Client(this.pid);
  final int pid;
  final calls = <Symbol>[];
  @override
  Future<DaemonStatus> daemonStatus() async {
    calls.add(#daemonStatus);
    return DaemonStatus(
      productVersion: '1.0.0',
      buildId: 'build',
      pid: pid,
      status: 'running',
      mode: 'windows_service',
    );
  }

  @override
  Future<void> close() async {
    calls.add(#close);
  }

  @override
  dynamic noSuchMethod(Invocation invocation) {
    calls.add(invocation.memberName);
    throw StateError('Unexpected service operation');
  }
}

void main() {
  test(
    'service identity is Windows-only and excludes user credentials',
    () async {
      expect(decodeGuiBootstrap(jsonEncode(_document)).isSuccess, isFalse);
      for (final extra in [
        {'token': '1' * 64},
        {'endpoint': 'ws://127.0.0.1:1/ipc'},
        {'serviceGeneration': ''},
        {'daemonPid': 0},
      ]) {
        expect(
          decodeGuiBootstrap(
            jsonEncode({..._document, ...extra}),
            allowWindowsService: true,
          ).isSuccess,
          isFalse,
        );
      }
      final service = (await _ServiceBootstrap().bootstrap()).value!;
      expect(service, isA<WindowsServiceBootstrap>());
      for (final connect in <IpcConnector>[
        connectWebSocketIpc,
        connectAndroidIpc,
        connectUnixSocketIpc,
      ]) {
        await expectLater(
          connect(service),
          throwsA(isA<IpcTransportException>()),
        );
      }
    },
  );
  for (final pid in [42, 43]) {
    test(
      'service status checks PID $pid and never subscribes or writes',
      () async {
        final client = _Client(pid);
        final c = GuiController(
          bootstrapper: _ServiceBootstrap(),
          connector: (_) async => client,
          reconnectDelay: const Duration(milliseconds: 5),
        );
        addTearDown(c.close);
        await c.start();
        if (pid == 42) {
          expect(c.state, GuiConnectionState.unsupported);
          expect(c.failure?.code, 'service_status_only');
          expect(c.connectionPresentation.statusTitle, '上次查询时运行中');
          expect(c.connectionPresentation.statusDetail, 'Windows 服务仅支持状态查询');
          await Future<void>.delayed(const Duration(milliseconds: 25));
        } else {
          expect(c.failure?.code, 'ipc_handshake_failed');
        }
        expect(c.snapshot, isNull);
        expect(c.canRestartCore, isFalse);
        await c.exitAndDisconnect();
        expect(client.calls, [#daemonStatus, #close]);
      },
    );
  }
}
