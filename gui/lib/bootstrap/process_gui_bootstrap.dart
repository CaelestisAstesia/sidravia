import 'dart:async';
import 'dart:convert';
import 'dart:io';

import '../platform/desktop_process.dart';

import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';

typedef DesktopBootstrapLauncher = Future<GuiBootstrapProcess> Function(
  String executable,
  List<String> arguments,
  String ownerStart,
);

class ProcessGuiBootstrap
    implements
        GuiBootstrapper,
        GuiExplicitStarter,
        GuiManagedBootstrapper,
        GuiHeadlessBootstrapper,
        GuiCoreRestarter {
  ProcessGuiBootstrap({
    this.logLevel,
    this.skipAutoLogin = false,
    this.startOnOpen = true,
    this.msiRecoveryOperation,
    this.timeout = const Duration(seconds: 145),
    this.maximumOutputBytes = 64 * 1024,
    bool Function()? isWindows,
    bool Function()? isLinux,
    String Function()? resolvedExecutable,
    Future<DesktopOwnerIdentity> Function()? ownerIdentity,
    DesktopBootstrapLauncher? launch,
  }) : _isWindows = isWindows ?? (() => Platform.isWindows),
       _isLinux = isLinux ?? (() => isWindows == null && Platform.isLinux),
       _resolvedExecutable =
           resolvedExecutable ?? (() => Platform.resolvedExecutable),
       _ownerIdentity = ownerIdentity ?? nativeDesktopOwnerIdentity,
       _launch = launch ?? _defaultLaunch;
  final String Function()? logLevel;
  final Duration timeout;
  final bool skipAutoLogin;
  final bool startOnOpen;
  final String? msiRecoveryOperation;
  bool _opened = false;

  @override
  Future<GuiBootstrapResult> startExplicitly() =>
      _run('bootstrap', logLevel?.call());
  final int maximumOutputBytes;
  final bool Function() _isWindows;
  final bool Function() _isLinux;
  final String Function() _resolvedExecutable;
  final Future<DesktopOwnerIdentity> Function() _ownerIdentity;
  final DesktopBootstrapLauncher _launch;

  static Future<GuiBootstrapProcess> _defaultLaunch(
    String executable,
    List<String> arguments,
    String ownerStart,
  ) async {
    return SystemDesktopProcess(
      await Process.start(
        executable,
        arguments,
        environment: {'SIDRAVIA_DESKTOP_OWNER_START': ownerStart},
      ),
    );
  }

  @override
  Future<GuiBootstrapResult> bootstrap() {
    final recovery = _opened ? null : msiRecoveryOperation;
    final start = !_opened && (startOnOpen || recovery != null);
    _opened = true;
    return start
        ? _run('bootstrap', logLevel?.call(), recoveryOperation: recovery)
        : _run('bootstrap', null, observeOnly: true);
  }

  @override
  Future<GuiBootstrapResult> connectManagedBackend() async {
    if (!_isWindows()) return _run('bootstrap', null, systemdOnly: true);
    final observed = await _run('bootstrap', null, observeOnly: true);
    if (observed.isSuccess && observed.value is! WindowsServiceBootstrap) {
      return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
    }
    return observed;
  }

  @override
  Future<GuiBootstrapResult> connectHeadlessBackend() =>
      _run('bootstrap', null, headlessOnly: true);
  @override
  Future<GuiBootstrapResult> restartCore(String level) =>
      _run('restart', level);
  Future<GuiBootstrapResult> _run(
    String operation,
    String? level, {
    bool observeOnly = false,
    bool systemdOnly = false,
    bool headlessOnly = false,
    String? recoveryOperation,
  }) async {
    if (!_isWindows() && !_isLinux()) {
      return const GuiBootstrapResult.failure(
        GuiBootstrapFailure.unsupportedPlatform,
      );
    }
    GuiBootstrapProcess? child;
    StreamIterator<List<int>>? out;
    StreamIterator<List<int>>? err;
    Future<int>? exitCode;
    var exited = false;
    try {
      final executable = desktopDaemonPath(
        _resolvedExecutable(),
        windows: _isWindows(),
      );
      final owner = await _ownerIdentity().timeout(timeout);
      child = await _launch(executable, [
        'gui',
        operation,
        if (observeOnly) '--observe-only',
        if (systemdOnly) '--systemd-only',
        if (headlessOnly) '--headless-only',
        if (!observeOnly &&
            !systemdOnly &&
            !headlessOnly &&
            (skipAutoLogin || recoveryOperation != null) &&
            operation == 'bootstrap')
          '--skip-auto-login',
        if (recoveryOperation != null) ...[
          '--msi-recovery-operation',
          recoveryOperation,
        ],
        if (level != null) ...['--log-level', level],
        '--owner-pid',
        '${owner.pid}',
      ], owner.start);
      out = StreamIterator(child.stdout);
      err = StreamIterator(child.stderr);
      exitCode = child.exitCode.then((code) {
        exited = true;
        return code;
      });
      // Observe all three futures immediately. Either pipe may fail while the
      // process is alive, and its exit alone does not guarantee both pipes end.
      final result =
          await Future.wait<Object>([
            exitCode,
            _readBounded(out),
            _readBounded(err),
          ], eagerError: true).timeout(
            operation == 'restart'
                ? Duration(seconds: _isLinux() ? 145 : 30)
                : timeout,
          );
      final exit = result[0] as int;
      final stdout = result[1] as List<int>;
      final stderr = result[2] as List<int>;
      if (exit != 0) {
        return GuiBootstrapResult.failure(
          decodeGuiBootstrapFailure(
            utf8.decode(stderr, allowMalformed: false),
            exit,
          ),
        );
      }
      return decodeGuiBootstrap(
        utf8.decode(stdout, allowMalformed: false),
        transport: _isLinux()
            ? ApplicationTransport.unix
            : ApplicationTransport.namedPipe,
        allowWindowsService:
            _isWindows() &&
            operation == 'bootstrap' &&
            !systemdOnly &&
            !headlessOnly &&
            recoveryOperation == null,
      );
    } on Object {
      if (child != null && !exited) child.kill();
      try {
        await Future.wait<void>([
          if (out != null) out.cancel(),
          if (err != null) err.cancel(),
          if (exitCode != null) exitCode.then<void>((_) {}),
        ]).timeout(const Duration(seconds: 2));
      } on Object {
        // Cleanup errors must not replace the safe failure or stall the UI.
      }
      return const GuiBootstrapResult.failure(GuiBootstrapFailure.failed);
    }
  }

  Future<List<int>> _readBounded(StreamIterator<List<int>> reader) async {
    final bytes = <int>[];
    while (await reader.moveNext()) {
      final chunk = reader.current;
      if (bytes.length + chunk.length > maximumOutputBytes) {
        throw const FormatException();
      }
      bytes.addAll(chunk);
    }
    return bytes;
  }
}
