import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/message_connection.dart';
import 'package:sidravia_gui/ipc/message_ipc_client.dart';
import 'package:sidravia_gui/ipc/stream_framing.dart';

/// The isolated trial runner and bridge are staged together by the
/// administrator. This connector has no product bootstrap entry.
Future<MessageIpcClient> connectWindowsPipeProbe({
  void Function(String)? trace,
}) => MessageIpcClient.connect(() => _WindowsPipeAttempt(trace));

class _WindowsPipeAttempt implements IpcConnectionAttempt {
  _WindowsPipeAttempt(this._trace) {
    ready = _connect();
  }

  final void Function(String)? _trace;
  _WindowsPipeMessages? _pending;
  bool _canceled = false;

  @override
  late final Future<IpcMessageConnection> ready;

  Future<IpcMessageConnection> _connect() async {
    if (!Platform.isWindows) {
      throw const IpcTransportException('ipc_connection_failed');
    }
    final directory = File(Platform.resolvedExecutable).parent.path;
    final bridge = '$directory${Platform.pathSeparator}sidraviapipeprobe.exe';
    if (FileSystemEntity.typeSync(bridge, followLinks: false) !=
        FileSystemEntityType.file) {
      throw const IpcTransportException('ipc_connection_failed');
    }
    try {
      _trace?.call('bridge_starting');
      final process = await Process.start(bridge, const [], runInShell: false);
      _trace?.call('bridge_started');
      final connection = _WindowsPipeMessages(process, _trace);
      _pending = connection;
      if (_canceled) throw const IpcTransportException('ipc_canceled');
      if (!await connection.acceptReady()) {
        throw const IpcTransportException('ipc_handshake_failed');
      }
      if (_canceled) throw const IpcTransportException('ipc_canceled');
      _trace?.call('bridge_verified');
      _pending = null;
      return connection;
    } on ProcessException {
      throw const IpcTransportException('ipc_connection_failed');
    } finally {
      await _pending?.close();
      _pending = null;
    }
  }

  @override
  void cancel() {
    _canceled = true;
    final pending = _pending;
    if (pending != null) unawaited(pending.close());
  }
}

class _WindowsPipeMessages implements IpcMessageConnection {
  _WindowsPipeMessages(this._process, this._trace)
    : _frames = StreamIterator(readIpcStreamMessages(_process.stdout)) {
    _process.stderr.drain<void>().ignore();
    _process.stdin.done.ignore();
  }

  final Process _process;
  final void Function(String)? _trace;
  final StreamIterator<String> _frames;
  Future<void>? _closing;

  Future<bool> acceptReady() async =>
      await _frames.moveNext() && _frames.current == 'windows-pipe-probe-ready';

  @override
  Stream<String> get messages async* {
    while (await _frames.moveNext()) {
      yield _frames.current;
    }
  }

  @override
  void send(String message) {
    final trace = _trace;
    if (trace != null) {
      final frame = jsonDecode(message);
      final method = frame is Map<String, dynamic> ? frame['method'] : null;
      if (const {
        'daemon.status',
        'daemon.issues',
        'profile.list',
        'configuration.list',
        'configuration.ordinary_automation',
        'update.status',
        'state.subscribe',
        'state.unsubscribe',
      }.contains(method)) {
        trace('sending_$method');
      }
    }
    _process.stdin.add(encodeIpcStreamMessage(message));
  }

  @override
  Future<void> close() => _closing ??= _close();

  Future<void> _close() async {
    const stopWithin = Duration(seconds: 2);
    try {
      await _process.stdin.close().timeout(stopWithin);
    } on Object {
      // The process may already have exited after pipe disconnect.
    }
    try {
      await _process.exitCode.timeout(stopWithin);
    } on TimeoutException {
      _process.kill();
      await _process.exitCode.timeout(stopWithin);
    } finally {
      await _frames.cancel();
    }
  }
}
