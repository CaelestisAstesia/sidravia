import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/platform/desktop_process.dart';
import 'package:sidravia_gui/bootstrap/process_gui_bootstrap.dart';

Future<DesktopOwnerIdentity> _owner() async =>
    (pid: 77, start: '133800000000000001');

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  const valid =
      '{"schemaVersion":1,"endpoint":"ws://127.0.0.1:4711/ipc","token":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef","productVersion":"0.2.0-dev","buildId":"fixture","daemonPid":42,"mode":"desktop"}';

  final windowsValid = valid.replaceFirst(
    'ws://127.0.0.1:4711/ipc',
    'npipe:///${'a' * 64}',
  );

  test('desktop IPC is selected by system across application modes', () {
    for (final mode in ['desktop', 'headless', 'systemd']) {
      final web = valid.replaceFirst('desktop', mode);
      final unix = web.replaceFirst(
        'ws://127.0.0.1:4711/ipc',
        'unix:///run/user/1000/sidravia/endpoint.sock',
      );
      final pipe = windowsValid.replaceFirst('desktop', mode);
      for (final transport in [
        ApplicationTransport.unix,
        ApplicationTransport.namedPipe,
      ]) {
        expect(
          decodeGuiBootstrap(web, transport: transport).isSuccess,
          isFalse,
        );
        expect(
          decodeGuiBootstrap(unix, transport: transport).isSuccess,
          transport == ApplicationTransport.unix,
        );
        expect(
          decodeGuiBootstrap(pipe, transport: transport).isSuccess,
          transport == ApplicationTransport.namedPipe && mode != 'systemd',
        );
      }
    }
  });

  test('service restart failure accepts only sanitized levels and exit 17', () {
    const document =
        '{"schemaVersion":1,"error":{"code":"service_restart_unconfirmed","message":"用户服务日志等级未确认。已保存等级为 debug，实际运行等级为 后台已停止。请检查用户服务状态后重试。"}}';
    expect(
      decodeGuiBootstrapFailure(document, 17).code,
      'service_restart_unconfirmed',
    );
    expect(decodeGuiBootstrapFailure(document, 15).code, 'bootstrap_failed');
    expect(
      decodeGuiBootstrapFailure(document.replaceFirst('debug', 'raw'), 17).code,
      'bootstrap_failed',
    );
  });

  test('strictly decodes the machine bootstrap success document', () {
    final result = decodeGuiBootstrap(valid);

    expect(result.isSuccess, isTrue);
    expect(
      (result.value as ApplicationBootstrap).endpoint.toString(),
      'ws://127.0.0.1:4711/ipc',
    );
    expect(result.value?.daemonPid, 42);
  });

  test('admits a Unix endpoint only from the Linux launcher', () {
    String withEndpoint(String endpoint) =>
        valid.replaceFirst('ws://127.0.0.1:4711/ipc', endpoint);

    const endpoint = 'unix:///run/user/1000/sidravia/endpoint.sock';
    expect(decodeGuiBootstrap(withEndpoint(endpoint)).isSuccess, isFalse);
    expect(
      (decodeGuiBootstrap(
                withEndpoint(endpoint),
                transport: ApplicationTransport.unix,
              ).value
              as ApplicationBootstrap)
          .endpoint
          .toString(),
      endpoint,
    );
    for (final rejected in [
      'ws://127.0.0.1:4711/ipc',
      'unix://remote/run/user/1000/endpoint.sock',
      'unix:relative.sock',
      'unix:///run/user/1000/endpoint.sock?unexpected=1',
    ]) {
      expect(
        decodeGuiBootstrap(
          withEndpoint(rejected),
          transport: ApplicationTransport.unix,
        ).isSuccess,
        isFalse,
        reason: rejected,
      );
    }
  });

  test('rejects malformed or unsafe success documents', () {
    for (final source in [
      valid.replaceFirst('}', ',"extra":true}'),
      valid.replaceFirst('127.0.0.1', 'example.test'),
      valid.replaceFirst('0123', 'ABCD'),
      valid.replaceFirst('ws://', 'ws://name@'),
      valid.replaceFirst('"desktop"', '"unknown"'),
    ]) {
      expect(decodeGuiBootstrap(source).isSuccess, isFalse);
    }
  });

  test('recognizes stable bootstrap failures including advanced mode', () {
    const mappings = <String, int>{
      'invalid_arguments': 2,
      'invalid_client_identity': 10,
      'unsupported_platform': 11,
      'mode_conflict': 12,
      'incompatible_build': 13,
      'startup_unconfirmed': 14,
      'bootstrap_failed': 15,
      'output_failed': 16,
      'multi_session': 21,
    };
    for (final entry in mappings.entries) {
      final failure = guiBootstrapFailures[entry.key]!;
      final document = jsonEncode({
        'schemaVersion': 1,
        'error': {'code': failure.code, 'message': failure.message},
      });
      expect(decodeGuiBootstrapFailure(document, entry.value).code, entry.key);
      expect(decodeGuiBootstrapFailure(document, 1).code, 'bootstrap_failed');
    }
    expect(
      decodeGuiBootstrapFailure('{"schemaVersion":1,"error":{}}', 15).code,
      'bootstrap_failed',
    );
  });

  test('uses local guidance for the real multi-session helper failure', () {
    const producedByDaemon =
        '{"schemaVersion":1,"error":{"code":"multi_session",'
        '"message":"多 Session 后台正在运行，请通过 CTL 管理"}}';

    for (final source in [
      producedByDaemon,
      producedByDaemon.replaceFirst(
        '多 Session 后台正在运行，请通过 CTL 管理',
        'Unrelated helper diagnostic',
      ),
    ]) {
      expect(
        decodeGuiBootstrapFailure(source, 21),
        same(guiBootstrapFailures['multi_session']),
      );
    }
  });

  test('rejects unsupported bootstrap failure identities and messages', () {
    String document({
      Object schema = 1,
      Object code = 'multi_session',
      Object? message = 'helper message',
    }) => jsonEncode({
      'schemaVersion': schema,
      'error': {'code': code, 'message': message},
    });

    for (final source in [
      document(schema: 2),
      document(schema: '1'),
      document(schema: 1.0),
      document(code: 'unrecognized_error'),
      document(code: 'installation_mismatch'),
      document(code: 21),
      document(message: ''),
      document(message: ' \n\t'),
      document(message: null),
      document(message: 21),
      document().replaceFirst('}}', ',"extra":true}}'),
    ]) {
      expect(
        decodeGuiBootstrapFailure(source, 21),
        same(GuiBootstrapFailure.failed),
        reason: source,
      );
    }
    expect(
      decodeGuiBootstrapFailure(document(), 20),
      same(GuiBootstrapFailure.failed),
    );
  });

  test('accepts only the confirmed layout error envelope', () {
    String document(String code, String message) => jsonEncode({
      'schemaVersion': 1,
      'error': {'code': code, 'message': message},
    });
    const message = '无法确认程序布局，请检查安装是否完整。';
    expect(
      decodeGuiBootstrapFailure(document('layout_conflict', message), 15).code,
      'layout_conflict',
    );
    expect(
      decodeGuiBootstrapFailure(document('layout_conflict', message), 14).code,
      'bootstrap_failed',
    );
    expect(
      decodeGuiBootstrapFailure(
        document('layout_conflict', 'private path'),
        15,
      ).code,
      'bootstrap_failed',
    );
  });

  test('uses sibling control executable, exact argv, and owner PID', () async {
    final child = _Process.completed(0, stdout: utf8.encode(windowsValid));
    String? executable;
    List<String>? arguments;
    final bootstrap = ProcessGuiBootstrap(
      ownerIdentity: _owner,
      isWindows: () => true,
      resolvedExecutable: () =>
          '${Platform.pathSeparator}fixture${Platform.pathSeparator}Sidravia.exe',
      launch: (path, argv, start) async {
        expect(start, '133800000000000001');
        executable = path;
        arguments = argv;
        return child;
      },
    );

    final result = await bootstrap.bootstrap();

    expect(result.isSuccess, isTrue);
    expect(File(executable!).parent.path, endsWith('fixture'));
    expect(File(executable!).uri.pathSegments.last, 'sidraviad.exe');
    expect(arguments, ['gui', 'bootstrap', '--owner-pid', '77']);
  });

  test(
    'ordinary and managed Windows bootstrap accept a verified service identity',
    () async {
      final reply = utf8.encode(
        jsonEncode({
          'schemaVersion': 1,
          'productVersion': '1.0.0',
          'buildId': 'build',
          'mode': 'windows_service',
          'daemonPid': 42,
          'serviceGeneration': 'a' * 64,
        }),
      );
      final launcher = ProcessGuiBootstrap(
        ownerIdentity: _owner,
        isWindows: () => true,
        resolvedExecutable: () => '/fixture/Sidravia.exe',
        launch: (_, args, _) async => _Process.completed(0, stdout: reply),
      );
      expect(
        (await launcher.bootstrap()).value,
        isA<WindowsServiceBootstrap>(),
      );
      expect(
        (await launcher.bootstrap()).value,
        isA<WindowsServiceBootstrap>(),
      );
      expect((await launcher.connectHeadlessBackend()).isSuccess, isFalse);
      expect(
        (await launcher.connectManagedBackend()).value,
        isA<WindowsServiceBootstrap>(),
      );
      expect((await launcher.restartCore('info')).isSuccess, isFalse);
    },
  );

  test('MSI recovery overrides startup preference only once', () async {
    final launches = <List<String>>[];
    const operation = '0123456789abcdef0123456789abcdef';
    final bootstrap = ProcessGuiBootstrap(
      ownerIdentity: _owner,
      isWindows: () => true,
      startOnOpen: false,
      msiRecoveryOperation: operation,
      resolvedExecutable: () =>
          '${Platform.pathSeparator}fixture${Platform.pathSeparator}Sidravia.exe',
      launch: (_, args, _) async {
        launches.add(args);
        return _Process.completed(0, stdout: utf8.encode(windowsValid));
      },
    );
    expect((await bootstrap.bootstrap()).isSuccess, isTrue);
    expect((await bootstrap.bootstrap()).isSuccess, isTrue);
    expect((await bootstrap.startExplicitly()).isSuccess, isTrue);
    expect(launches, [
      [
        'gui',
        'bootstrap',
        '--skip-auto-login',
        '--msi-recovery-operation',
        operation,
        '--owner-pid',
        '77',
      ],
      ['gui', 'bootstrap', '--observe-only', '--owner-pid', '77'],
      ['gui', 'bootstrap', '--owner-pid', '77'],
    ]);
  });

  test(
    'native identity channel transports an exact integer generation',
    () async {
      const channel = MethodChannel('sidravia/desktop');
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      messenger.setMockMethodCallHandler(channel, (call) async {
        expect(call.method, 'getOwnerIdentity');
        return {'pid': 77, 'start': '133800000000000001'};
      });
      addTearDown(() => messenger.setMockMethodCallHandler(channel, null));
      expect(await nativeDesktopOwnerIdentity(), await _owner());
      messenger.setMockMethodCallHandler(channel, (_) async => {'pid': 77});
      var launched = false;
      final result = await ProcessGuiBootstrap(
        isWindows: () => true,
        launch: (_, _, _) async {
          launched = true;
          return _Process.completed(0, stdout: utf8.encode(windowsValid));
        },
      ).bootstrap();
      expect(result.failure?.code, 'bootstrap_failed');
      expect(launched, isFalse);
    },
  );

  test('Linux bootstrap uses the native sibling name and owner', () async {
    String? path;
    final result = await ProcessGuiBootstrap(
      ownerIdentity: _owner,
      isWindows: () => false,
      isLinux: () => true,
      resolvedExecutable: () => '/fixture/sidravia_gui',
      launch: (exe, args, _) async {
        path = exe;
        return _Process.completed(
          0,
          stdout: utf8.encode(
            valid.replaceFirst(
              'ws://127.0.0.1:4711/ipc',
              'unix:///run/user/1000/sidravia/endpoint.sock',
            ),
          ),
        );
      },
    ).bootstrap();
    expect(result.isSuccess, isTrue);
    expect(File(path!).parent.path, File('/fixture/sidravia_gui').parent.path);
    expect(File(path!).uri.pathSegments.last, 'sidraviad');
  });

  test('bounds output, kills a live child, and settles both readers', () async {
    final child = _Process.completed(0, stdout: List<int>.filled(5, 1));
    final result = await ProcessGuiBootstrap(
      ownerIdentity: _owner,
      isWindows: () => true,
      maximumOutputBytes: 4,
      launch: (_, _, _) async => child,
    ).bootstrap();

    expect(result.failure?.code, 'bootstrap_failed');
    expect(child.killed, isFalse);

    final timedOut = _Process.pending();
    final timedResult = await ProcessGuiBootstrap(
      ownerIdentity: _owner,
      isWindows: () => true,
      timeout: Duration.zero,
      launch: (_, _, _) async => timedOut,
    ).bootstrap();
    expect(timedResult.failure?.code, 'bootstrap_failed');
    expect(timedOut.killed, isTrue);
    expect(timedOut.readersClosed, isTrue);
  });

  test('waits for exit and both stream readers before returning', () async {
    final child = _Process.pending();
    final pending = ProcessGuiBootstrap(
      ownerIdentity: _owner,
      isWindows: () => true,
      launch: (_, _, _) async => child,
    ).bootstrap();
    child.exits.complete(0);
    await Future<void>.delayed(Duration.zero);
    expect(child.readersClosed, isFalse);
    child.stdoutController.add(utf8.encode(windowsValid));
    await child.closeReaders();
    expect((await pending).isSuccess, isTrue);
  });

  for (final overflow in [true, false]) {
    test(
      'reader failure ends a live bootstrap child: overflow=$overflow',
      () async {
        final child = _Process.pending();
        final pending = ProcessGuiBootstrap(
          ownerIdentity: _owner,
          isWindows: () => true,
          maximumOutputBytes: 4,
          launch: (_, _, _) async => child,
        ).bootstrap();
        if (overflow) {
          child.stdoutController.add([1, 2, 3, 4, 5]);
        } else {
          child.stderrController.addError(StateError('fixture stream error'));
        }
        final result = await pending.timeout(const Duration(seconds: 2));
        expect(result.failure?.code, 'bootstrap_failed');
        expect(child.killed, isTrue);
        expect(await child.exitCode, -1);
        expect(child.readersClosed, isTrue);
      },
    );
  }

  test('bootstrap deadline still applies after process exit', () async {
    final child = _Process.pending()..exits.complete(0);
    addTearDown(child.closeReaders);
    final result = await ProcessGuiBootstrap(
      ownerIdentity: _owner,
      isWindows: () => true,
      timeout: Duration.zero,
      launch: (_, _, _) async => child,
    ).bootstrap().timeout(const Duration(seconds: 2));
    expect(result.failure?.code, 'bootstrap_failed');
    expect(child.killed, isFalse);
    expect(child.stdoutController.hasListener, isFalse);
    expect(child.stderrController.hasListener, isFalse);
  });

  test('nonzero exit discards stdout and decodes only strict stderr', () async {
    final child = _Process.completed(
      12,
      stdout: utf8.encode(windowsValid),
      stderr: utf8.encode(
        '{"schemaVersion":1,"error":{"code":"mode_conflict","message":"其他运行模式正在使用后台服务"}}',
      ),
    );
    final result = await ProcessGuiBootstrap(
      ownerIdentity: _owner,
      isWindows: () => true,
      launch: (_, _, _) async => child,
    ).bootstrap();
    expect(result.failure?.code, 'mode_conflict');
  });

  test('unsupported platforms return the stable Unsupported state', () async {
    if (Platform.isWindows || Platform.isLinux) return;
    final result = await ProcessGuiBootstrap().bootstrap();

    expect(result.failure?.code, 'unsupported_platform');
  });
}

class _Process implements GuiBootstrapProcess {
  _Process.pending()
    : exits = Completer<int>(),
      stdoutController = StreamController<List<int>>(),
      stderrController = StreamController<List<int>>();

  _Process.completed(int exit, {List<int>? stdout, List<int>? stderr})
    : exits = Completer<int>()..complete(exit),
      stdoutController = StreamController<List<int>>(),
      stderrController = StreamController<List<int>>() {
    if (stdout != null) stdoutController.add(stdout);
    if (stderr != null) stderrController.add(stderr);
    unawaited(closeReaders());
  }

  final Completer<int> exits;
  final StreamController<List<int>> stdoutController;
  final StreamController<List<int>> stderrController;
  var killed = false;

  bool get readersClosed =>
      stdoutController.isClosed && stderrController.isClosed;

  @override
  Stream<List<int>> get stdout => stdoutController.stream;
  @override
  Stream<List<int>> get stderr => stderrController.stream;
  @override
  Future<int> get exitCode => exits.future;

  Future<void> closeReaders() async {
    await stdoutController.close();
    await stderrController.close();
  }

  @override
  bool kill() {
    killed = true;
    if (!exits.isCompleted) exits.complete(-1);
    unawaited(closeReaders());
    return true;
  }
}
