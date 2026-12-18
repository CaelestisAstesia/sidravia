import 'dart:async';
import 'dart:io';

import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/message_connection.dart';
import 'package:sidravia_gui/ipc/message_ipc_client.dart';

Future<MessageIpcClient> connectWebSocketIpc(
  GuiBootstrap bootstrap, {
  Duration requestTimeout = const Duration(seconds: 5),
}) => MessageIpcClient.connect(
  () => _WebSocketAttempt(bootstrap),
  requestTimeout: requestTimeout,
);

class _WebSocketAttempt implements IpcConnectionAttempt {
  _WebSocketAttempt(GuiBootstrap bootstrap) {
    ready = _open(bootstrap);
  }

  final _http = HttpClient();

  @override
  late final Future<IpcMessageConnection> ready;

  Future<IpcMessageConnection> _open(GuiBootstrap bootstrap) async {
    try {
      if (bootstrap is! ApplicationBootstrap) {
        throw const IpcTransportException('ipc_handshake_failed');
      }
      final socket = await WebSocket.connect(
        bootstrap.endpoint.toString(),
        headers: {
          'Authorization': 'Bearer ${bootstrap.token}',
          'Sidravia-Build-ID': bootstrap.buildId,
        },
        customClient: _http,
      );
      return _WebSocketMessages(socket);
    } on WebSocketException {
      throw const IpcTransportException('ipc_handshake_failed');
    } finally {
      _http.close();
    }
  }

  @override
  void cancel() => _http.close(force: true);
}

class _WebSocketMessages implements IpcMessageConnection {
  _WebSocketMessages(this._socket);

  final WebSocket _socket;

  @override
  Stream<Object?> get messages => _socket;

  @override
  void send(String message) {
    try {
      _socket.add(message);
    } on SocketException {
      throw const IpcTransportException('ipc_disconnected');
    } on WebSocketException {
      throw const IpcTransportException('ipc_disconnected');
    }
  }

  @override
  Future<void> close() async {
    await _socket.close(WebSocketStatus.normalClosure);
  }
}
