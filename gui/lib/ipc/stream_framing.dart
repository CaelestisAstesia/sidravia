import 'dart:convert';
import 'dart:typed_data';

import 'package:sidravia_gui/ipc/ipc_models.dart';

const _frameHeaderBytes = 4;
const _maximumFrameBytes = 16 * 1024 * 1024;

/// Encodes one UTF-8 message for a local byte stream.
Uint8List encodeIpcStreamMessage(String message) {
  final data = utf8.encode(message);
  if (data.length > _maximumFrameBytes) throw const IpcProtocolException();
  final frame = Uint8List(_frameHeaderBytes + data.length);
  ByteData.sublistView(frame).setUint32(0, data.length);
  frame.setRange(_frameHeaderBytes, frame.length, data);
  return frame;
}

/// Decodes length-prefixed messages without relying on the stream chunk layout.
Stream<String> readIpcStreamMessages(Stream<List<int>> incoming) async* {
  final header = Uint8List(_frameHeaderBytes);
  var headerUsed = 0;
  int? length;
  final data = BytesBuilder();
  await for (final bytes in incoming) {
    final chunk = bytes is Uint8List ? bytes : Uint8List.fromList(bytes);
    var offset = 0;
    while (offset < chunk.length) {
      if (length == null) {
        final missing = _frameHeaderBytes - headerUsed;
        final available = chunk.length - offset;
        final consumed = missing < available ? missing : available;
        header.setRange(headerUsed, headerUsed + consumed, chunk, offset);
        headerUsed += consumed;
        offset += consumed;
        if (headerUsed < _frameHeaderBytes) continue;

        length = ByteData.sublistView(header).getUint32(0);
        if (length > _maximumFrameBytes) throw const IpcProtocolException();
      }
      final missing = length - data.length;
      final available = chunk.length - offset;
      final consumed = missing < available ? missing : available;
      data.add(Uint8List.sublistView(chunk, offset, offset + consumed));
      offset += consumed;
      if (data.length == length) {
        final frame = data.takeBytes();
        try {
          yield utf8.decode(frame);
        } on FormatException {
          throw const IpcProtocolException();
        }
        length = null;
        headerUsed = 0;
      }
    }
  }
  if (headerUsed != 0) throw const IpcProtocolException();
}
