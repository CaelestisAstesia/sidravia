import 'dart:async';
import 'dart:io';

import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/message_connection.dart';
import 'package:sidravia_gui/ipc/message_ipc_client.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';
import 'package:sidravia_gui/ipc/stream_framing.dart';

/// A private child owns the verified service handle for this connection.
/// Only the installed-service status tool opts in to this transport.
Future<SidraviaIpcClient> connectWindowsServiceIpc() =>
    MessageIpcClient.connect(_ServiceAttempt.new);

class _ServiceAttempt implements IpcConnectionAttempt {
  bool _canceled = false;

  @override
  late final Future<IpcMessageConnection> ready = _start();

  Future<IpcMessageConnection> _start() async {
    if (!Platform.isWindows) {
      throw const IpcTransportException('ipc_connection_failed');
    }
    final executable = File(Platform.resolvedExecutable).parent.uri
        .resolve('sidraviad.exe')
        .toFilePath();
    if (FileSystemEntity.typeSync(executable, followLinks: false) !=
        FileSystemEntityType.file) {
      throw const IpcTransportException('ipc_connection_failed');
    }
    final process = await Process.start(executable, const [
      'gui',
      'service-stream',
    ]);
    final connection = _ServiceMessages(process);
    if (_canceled) {
      await connection.close();
      throw const IpcTransportException('ipc_canceled');
    }
    return connection;
  }

  @override
  void cancel() {
    _canceled = true;
  }
}

class _ServiceMessages implements IpcMessageConnection {
  _ServiceMessages(this._child) {
    _child.stderr.drain<void>().ignore();
    _child.stdin.done.ignore();
  }

  final Process _child;
  Future<void>? _closing;

  @override
  Stream<String> get messages => readIpcStreamMessages(_child.stdout);

  @override
  void send(String message) {
    _child.stdin.add(encodeIpcStreamMessage(message));
  }

  @override
  Future<void> close() => _closing ??= _stop();

  Future<void> _stop() async {
    // EOF asks the relay to close its service pipe. Don't wait for a blocked
    // stdin flush before starting the deadline for process termination.
    _child.stdin.close().ignore();
    const limit = Duration(seconds: 2);
    try {
      await _child.exitCode.timeout(limit);
    } on TimeoutException {
      _child.kill();
      await _child.exitCode.timeout(limit);
    }
  }
}
