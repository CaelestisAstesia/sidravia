import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/bootstrap/android_ipc_connection.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';
import 'package:sidravia_gui/ipc/state_models.dart';
import 'package:sidravia_gui/ipc/state_subscription.dart';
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

class _Client
    implements
        SidraviaIpcClient,
        SidraviaStateClient,
        SidraviaOrdinaryAutomationClient,
        SidraviaOverrideClient,
        SidraviaDesktopClient,
        SidraviaMaintenanceClient {
  _Client(this.pid);
  final int pid;
  final subscription = _Subscription();
  final calls = <Symbol>[];
  OrdinaryAutomation? automation;

  @override
  Future<OrdinaryAutomation?> ordinaryAutomation() async {
    calls.add(#ordinaryAutomation);
    return automation;
  }

  @override
  Future<OrdinaryAutomation> updateOrdinaryAutomation({
    ConfigurationSummary? target,
    bool? autoLogin,
    bool? autoReconnect,
    bool allowInsecureStorage = false,
  }) async {
    calls.add(#updateOrdinaryAutomation);
    expect(allowInsecureStorage, isFalse);
    return automation = OrdinaryAutomation(
      selectedConfigurationId:
          target?.id ?? automation!.selectedConfigurationId,
      autoLogin: autoLogin ?? automation!.autoLogin,
      autoReconnect: autoReconnect ?? automation!.autoReconnect,
    );
  }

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
  Future<List<InstitutionProfile>> profileList() async {
    calls.add(#profileList);
    return [];
  }

  @override
  Future<List<ConfigurationSummary>> configurationList() async {
    calls.add(#configurationList);
    return [];
  }

  @override
  Future<StateSubscription> subscribeStateEvents() async {
    calls.add(#subscribeStateEvents);
    return subscription;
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

class _Multiple extends _Client {
  _Multiple() : super(42);
  (String, String)? selected;
  @override
  Future<List<ConfigurationSummary>> configurationList() async => [
    for (final id in ['first', 'second'])
      ConfigurationSummary(
        id: id,
        displayName: id,
        institutionProfileId: 'test',
        institutionDisplayName: 'Test',
        authenticationProtocolId: 'test',
        username: id,
        credentialStored: true,
        storageProtection: 'protected',
        version: 'v-$id',
      ),
  ];
  @override
  Future<SessionSummary> startConfigurationVersion(
    String id,
    String version,
  ) async {
    selected = (id, version);
    return SessionSummary(
      id: 'session',
      displayName: id,
      accountName: id,
      state: SessionState.authenticating,
      intent: SessionIntent.maintainAuthentication,
      configurationId: id,
    );
  }
}

class _Subscription implements StateSubscription {
  @override
  final initial = StateBootstrap(
    sessions: [],
    network: NetworkInterfacesSnapshot(
      available: false,
      revision: BigInt.zero,
      interfaces: [],
    ),
  );
  final source = StreamController<StateEvent>();
  @override
  Stream<StateEvent> get events => source.stream;
  @override
  Future<void> close() => source.close();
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
  test(
    'service events update the snapshot and disconnect disables mutations',
    () async {
      final client = _Client(42);
      final controller = GuiController(
        bootstrapper: _ServiceBootstrap(),
        connector: (_) async => client,
      );
      addTearDown(controller.close);
      await controller.start();
      final stream = client.subscription.source;
      stream.add(
        NetworkChanged(
          NetworkInterfacesSnapshot(
            available: true,
            revision: BigInt.one,
            interfaces: [],
          ),
        ),
      );
      await Future<void>.delayed(Duration.zero);
      expect(controller.snapshot?.network?.revision, BigInt.one);
      await stream.close();
      await Future<void>.delayed(Duration.zero);
      expect(controller.state, GuiConnectionState.stale);
      expect(controller.capabilities.catalogReady, isFalse);
      expect(client.calls.last, #close);
    },
  );
  test(
    'service can start a versioned selection without override editing',
    () async {
      final client = _Multiple();
      final c = GuiController(
        bootstrapper: _ServiceBootstrap(),
        connector: (_) async => client,
      );
      addTearDown(c.close);
      await c.start();
      expect(c.supportsOverrideEditing, isFalse);
      expect(c.connectionPresentation.primaryEnabled, isTrue);
      final target = c.snapshot!.configurations.last;
      final generation = c.connectionGeneration;
      expect(
        c.canConnectSelectedConfiguration(target, generation: generation - 1),
        isFalse,
      );
      expect(
        await c.connectSelectedConfiguration(target, generation: generation),
        isTrue,
      );
      expect(client.selected, ('second', 'v-second'));
    },
  );
  test('service automation follows the verified connection and stops on disconnect', () async {
    final client = _Multiple()
      ..automation = const OrdinaryAutomation(
        selectedConfigurationId: 'first',
        autoLogin: false,
        autoReconnect: false,
      );
    final c = GuiController(
      bootstrapper: _ServiceBootstrap(),
      connector: (_) async => client,
    );
    addTearDown(c.close);
    await c.start();
    expect(c.capabilities.selectedConfiguration?.id, 'first');
    expect(c.capabilities.ordinaryAutomation?.autoLogin, isFalse);
    expect(
      await c.setOrdinaryAutomation(target: c.snapshot!.configurations.last),
      isTrue,
    );
    expect(c.capabilities.selectedConfiguration?.id, 'second');
    expect(await c.setOrdinaryAutomation(autoLogin: true), isTrue);
    expect(await c.setOrdinaryAutomation(autoReconnect: true), isTrue);
    expect(c.capabilities.ordinaryAutomation?.autoLogin, isTrue);
    expect(c.capabilities.ordinaryAutomation?.autoReconnect, isTrue);
    expect(c.supportsOverrideEditing, isFalse);
    expect(c.canRestartCore, isFalse);
    await client.subscription.source.close();
    await Future<void>.delayed(Duration.zero);
    expect(c.capabilities.canSetOrdinaryAutomation, isFalse);
    expect(await c.setOrdinaryAutomation(autoLogin: false), isFalse);
    expect(
      client.calls.where((call) => call == #updateOrdinaryAutomation),
      hasLength(3),
    );
  });
  for (final pid in [42, 43]) {
    test(
      'service checks PID $pid before opening a shared subscription',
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
          expect(c.state, GuiConnectionState.ready);
          expect(c.snapshot?.network?.revision, BigInt.zero);
          expect(c.snapshot?.ordinaryAutomation, isNull);
          expect(await c.setOrdinaryAutomation(autoLogin: true), isFalse);
          expect(c.supportsOverrideEditing, isFalse);
        } else {
          expect(c.failure?.code, 'ipc_handshake_failed');
          expect(c.snapshot, isNull);
        }
        expect(c.canRestartCore, isFalse);
        await c.exitAndDisconnect();
        expect(client.calls, [
          #daemonStatus,
          if (pid == 42) ...[
            #profileList,
            #configurationList,
            #ordinaryAutomation,
            #subscribeStateEvents,
          ],
          #close,
        ]);
      },
    );
  }
}
