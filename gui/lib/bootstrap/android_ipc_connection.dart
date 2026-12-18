import 'dart:async';
import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/message_connection.dart';
import 'package:sidravia_gui/ipc/message_ipc_client.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';

import 'gui_bootstrap.dart';

Future<SidraviaIpcClient> connectAndroidIpc(GuiBootstrap bootstrap) async {
  if (bootstrap is! ApplicationBootstrap) {
    throw const IpcTransportException('ipc_handshake_failed');
  }
  return MessageIpcClient.connect(
    () => _AndroidConnectionAttempt(bootstrap.token),
  );
}

const _channel = MethodChannel('sidravia/android_frames');
const _disconnected = IpcTransportException('ipc_disconnected');

class _AndroidConnectionAttempt implements IpcConnectionAttempt {
  _AndroidConnectionAttempt(String generation) {
    ready = _open(generation);
  }

  @override
  late final Future<IpcMessageConnection> ready;
  _AndroidMessageConnection? _connection;
  bool _canceled = false;

  Future<IpcMessageConnection> _open(String generation) async {
    try {
      final id = await _channel.invokeMethod<int>('open', {
        'generation': generation,
      });
      if (id == null || id <= 0) {
        throw const IpcTransportException('ipc_connection_failed');
      }
      final connection = _AndroidMessageConnection(id);
      _connection = connection;
      if (_canceled) {
        await connection.close();
        throw _disconnected;
      }
      return connection;
    } on PlatformException {
      throw const IpcTransportException('ipc_connection_failed');
    } on MissingPluginException {
      throw const IpcTransportException('ipc_connection_failed');
    }
  }

  @override
  void cancel() {
    _canceled = true;
    final connection = _connection;
    if (connection != null) unawaited(connection.close());
  }
}

class _AndroidMessageConnection implements IpcMessageConnection {
  _AndroidMessageConnection(this._id) {
    _messages = StreamController<Object?>(
      onListen: () => unawaited(_readFrames()),
    );
  }

  final int _id;
  late final StreamController<Object?> _messages;
  Future<void> _sent = Future<void>.value();
  Future<void>? _closing;

  @override
  Stream<Object?> get messages => _messages.stream;

  Future<void> _readFrames() async {
    try {
      while (_closing == null) {
        final frame = await _channel.invokeMethod<Uint8List>('read', {
          'id': _id,
        });
        if (frame == null || _closing != null) break;
        _messages.add(utf8.decode(frame));
      }
    } on FormatException {
      _fail(const IpcProtocolException());
    } on Object {
      _fail(_disconnected);
    } finally {
      await close();
    }
  }

  @override
  void send(String message) {
    if (_closing != null) throw _disconnected;
    // A fast reply may arrive before the platform has completed the previous
    // send call. Its acknowledgment is the worker's next-write boundary.
    _sent = _sent.then((_) async {
      if (_closing == null) await _writeFrame(message);
    });
  }

  Future<void> _writeFrame(String message) async {
    try {
      await _channel.invokeMethod<void>('send', {
        'id': _id,
        'bytes': Uint8List.fromList(utf8.encode(message)),
      });
    } on Object {
      _fail(_disconnected);
    }
  }

  void _fail(Object error) {
    if (_closing != null) return;
    _messages.addError(error);
    unawaited(close());
  }

  @override
  Future<void> close() => _closing ??= _detach();

  Future<void> _detach() async {
    try {
      await _channel.invokeMethod<void>('close', {'id': _id});
    } on Object {
      // If the plugin was detached, it already closed its native connections.
    } finally {
      unawaited(_messages.close());
    }
  }
}
