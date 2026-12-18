import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/ipc/stream_framing.dart';

void main() {
  test(
    'reads fragmented and adjacent frames as complete UTF-8 messages',
    () async {
      final first = encodeIpcStreamMessage('状态');
      final second = encodeIpcStreamMessage('next');
      expect(first.take(4), [0, 0, 0, 6]);
      final incoming = Stream<List<int>>.fromIterable([
        first.sublist(0, 1),
        first.sublist(1, 5),
        [...first.sublist(5), ...encodeIpcStreamMessage(''), ...second],
      ]);
      expect(await readIpcStreamMessages(incoming).toList(), [
        '状态',
        '',
        'next',
      ]);
    },
  );

  test('rejects an oversized, partial, or invalid UTF-8 frame', () async {
    for (final frame in [
      [1, 0, 0, 1],
      [0, 0, 0, 2, 1],
      [0, 0, 0, 1, 0xff],
    ]) {
      await expectLater(
        readIpcStreamMessages(Stream<List<int>>.value(frame)),
        emitsError(isA<IpcProtocolException>()),
      );
    }
  });
}
