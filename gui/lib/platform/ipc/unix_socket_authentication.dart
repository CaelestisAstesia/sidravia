import 'dart:convert';
import 'dart:ffi';
import 'dart:math';

import 'package:ffi/ffi.dart';

const _version = 'sidravia-local-v2';
const _sha256 = 2; // G_CHECKSUM_SHA256.
final _hex = RegExp(r'^[0-9a-f]{64}$');
final _glib = DynamicLibrary.open('libglib-2.0.so.0');
final _hmac = _glib
    .lookupFunction<
      Pointer<Utf8> Function(
        Int32,
        Pointer<Uint8>,
        UintPtr,
        Pointer<Uint8>,
        UintPtr,
      ),
      Pointer<Utf8> Function(int, Pointer<Uint8>, int, Pointer<Uint8>, int)
    >('g_compute_hmac_for_data');
final _free = _glib
    .lookupFunction<Void Function(Pointer<Utf8>), void Function(Pointer<Utf8>)>(
      'g_free',
    );

/// Authenticates a local Unix connection that has passed the kernel peer check.
/// The runtime generation token is a key and never a transmitted message.
Future<bool> authenticateUnixSocket({
  required String buildId,
  required String token,
  required void Function(String) send,
  required Future<String?> Function() receive,
}) async {
  final secure = Random.secure();
  final clientNonce = List.generate(
    32,
    (_) => secure.nextInt(256).toRadixString(16).padLeft(2, '0'),
  ).join();
  send('$_version\n$clientNonce');

  final response = await receive();
  final parts = response?.split('\n');
  if (parts == null ||
      parts.length != 2 ||
      !_hex.hasMatch(parts[0]) ||
      !_hex.hasMatch(parts[1])) {
    return false;
  }
  final serverNonce = parts[0];
  String proof(String role) => _signature(
    token,
    [_version, role, buildId, clientNonce, serverNonce].join('\n'),
  );
  if (!_matches(parts[1], proof('server'))) return false;

  send(proof('client'));
  return await receive() == '$_version\nok';
}

String _signature(String token, String message) => using((arena) {
  final key = utf8.encode(token);
  final data = utf8.encode(message);
  final keyPointer = arena<Uint8>(key.length);
  final keyBuffer = keyPointer.asTypedList(key.length)..setAll(0, key);
  final messagePointer = arena<Uint8>(data.length);
  messagePointer.asTypedList(data.length).setAll(0, data);
  final output = _hmac(
    _sha256,
    keyPointer,
    key.length,
    messagePointer,
    data.length,
  );
  keyBuffer.fillRange(0, key.length, 0);
  if (output == nullptr) throw StateError('GLib could not compute IPC proof');
  try {
    return output.toDartString();
  } finally {
    _free(output);
  }
});

bool _matches(String actual, String expected) {
  if (actual.length != expected.length) return false;
  var diff = 0;
  for (var offset = 0; offset < actual.length; offset++) {
    diff |= actual.codeUnitAt(offset) ^ expected.codeUnitAt(offset);
  }
  return diff == 0;
}
