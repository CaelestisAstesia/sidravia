import 'dart:async';
import 'dart:ffi';
import 'dart:io';
import 'dart:typed_data';

import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/message_connection.dart';
import 'package:sidravia_gui/ipc/message_ipc_client.dart';
import 'package:sidravia_gui/ipc/stream_framing.dart';
import 'package:sidravia_gui/platform/ipc/unix_socket_authentication.dart';

Future<MessageIpcClient> connectUnixSocketIpc(GuiBootstrap bootstrap) =>
    MessageIpcClient.connect(() => _UnixAttempt(bootstrap));

const _linuxPeerCredentials = 17; // SO_PEERCRED on Linux x64 and ARM64.
final _effectiveUid = DynamicLibrary.process()
    .lookupFunction<Uint32 Function(), int Function()>('geteuid');

class _UnixAttempt implements IpcConnectionAttempt {
  _UnixAttempt(GuiBootstrap bootstrap) {
    ready = _connect(bootstrap);
  }

  ConnectionTask<Socket>? _task;
  _UnixMessages? _pending;
  bool _canceled = false;

  @override
  late final Future<IpcMessageConnection> ready;

  Future<IpcMessageConnection> _connect(GuiBootstrap bootstrap) async {
    if (bootstrap is! ApplicationBootstrap) {
      throw const IpcTransportException('ipc_handshake_failed');
    }
    final path = Uri.decodeComponent(bootstrap.endpoint.path);
    if (!_privateSocketPath(path)) {
      throw const IpcTransportException('ipc_handshake_failed');
    }

    try {
      final task = await Socket.startConnect(
        InternetAddress(path, type: InternetAddressType.unix),
        0,
      );
      _task = task;
      if (_canceled) task.cancel();
      final socket = await task.socket;
      final connection = _UnixMessages(socket);
      _pending = connection;
      if (_canceled) throw const IpcTransportException('ipc_canceled');
      if (!_verifiedLinuxPeer(socket, bootstrap.daemonPid)) {
        throw const IpcTransportException('ipc_handshake_failed');
      }
      if (!await authenticateUnixSocket(
        buildId: bootstrap.buildId,
        token: bootstrap.token,
        send: connection.send,
        receive: connection.read,
      )) {
        throw const IpcTransportException('ipc_handshake_failed');
      }
      if (_canceled) throw const IpcTransportException('ipc_canceled');
      _pending = null;
      return connection;
    } on SocketException {
      throw const IpcTransportException('ipc_connection_failed');
    } on FormatException {
      throw const IpcTransportException('ipc_handshake_failed');
    } finally {
      _task = null;
      await _pending?.close();
      _pending = null;
    }
  }

  @override
  void cancel() {
    _canceled = true;
    _task?.cancel();
    final pending = _pending;
    if (pending != null) unawaited(pending.close());
  }
}

bool _privateSocketPath(String path) {
  var root = Platform.environment['XDG_RUNTIME_DIR'] ?? '';
  final flatpakId = Platform.environment['FLATPAK_ID'];
  if (flatpakId != null &&
      flatpakId.isNotEmpty &&
      !RegExp(r'^[A-Za-z0-9_.-]+$').hasMatch(flatpakId)) {
    return false;
  }
  if (flatpakId == '.' || flatpakId == '..') return false;
  final headless = root.isEmpty && (flatpakId == null || flatpakId.isEmpty);
  if (headless) root = '/run/user/${_effectiveUid()}';
  if (!root.startsWith('/')) return false;
  final runtime = flatpakId == null || flatpakId.isEmpty
      ? root
      : '$root/app/$flatpakId';
  final tempDirectory = '/tmp/sidravia-${_effectiveUid()}';
  final temporary =
      (flatpakId == null || flatpakId.isEmpty) &&
      File(path).parent.path == tempDirectory;
  final directory = temporary ? tempDirectory : '$runtime/sidravia';
  if (File(path).parent.path != directory ||
      !RegExp(r'^[0-9a-f]{24}\.sock$').hasMatch(path.split('/').last)) {
    return false;
  }
  for (final candidate in [if (!temporary) runtime, directory]) {
    if (FileSystemEntity.typeSync(candidate, followLinks: false) !=
            FileSystemEntityType.directory ||
        (FileStat.statSync(candidate).mode & 0x1ff) != 0x1c0) {
      return false;
    }
  }
  return FileSystemEntity.typeSync(path, followLinks: false) ==
          FileSystemEntityType.unixDomainSock &&
      (FileStat.statSync(path).mode & 0x1ff) == 0x180;
}

bool _verifiedLinuxPeer(Socket socket, int expectedPid) {
  try {
    // Linux struct ucred is pid_t, uid_t, gid_t on both supported targets.
    final raw = socket.getRawOption(
      RawSocketOption(
        RawSocketOption.levelSocket,
        _linuxPeerCredentials,
        Uint8List(12),
      ),
    );
    if (raw.length != 12) return false;
    final credentials = ByteData.sublistView(raw);
    final pid = credentials.getInt32(0, Endian.host);
    final uid = credentials.getUint32(4, Endian.host);
    // A peer cannot be seen across some Flatpak PID namespace boundaries.
    // The same effective UID and per-generation hello still apply there.
    return uid == _effectiveUid() && (pid == expectedPid || pid == 0);
  } on SocketException {
    return false;
  }
}

class _UnixMessages implements IpcMessageConnection {
  _UnixMessages(this._socket)
    : _frames = StreamIterator(readIpcStreamMessages(_socket));

  final Socket _socket;
  final StreamIterator<String> _frames;
  Future<void>? _closing;

  Future<String?> read() async =>
      await _frames.moveNext() ? _frames.current : null;

  @override
  Stream<String> get messages async* {
    while (await _frames.moveNext()) {
      yield _frames.current;
    }
  }

  @override
  void send(String message) {
    try {
      _socket.add(encodeIpcStreamMessage(message));
    } on SocketException {
      throw const IpcTransportException('ipc_disconnected');
    }
  }

  @override
  Future<void> close() => _closing ??= _close();

  Future<void> _close() async {
    _socket.destroy();
    await _frames.cancel();
  }
}
