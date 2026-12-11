import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/ipc/message_connection.dart';
import 'package:sidravia_gui/ipc/message_ipc_client.dart';

void main() {
  test(
    'closing interrupts the read that reader cancellation depends on',
    () async {
      final transport = _PendingRead();
      addTearDown(transport.close);
      final client = await MessageIpcClient.connect(() => _Attempt(transport));

      await client.close().timeout(const Duration(milliseconds: 300));
      expect(transport.closed.isCompleted, isTrue);
      expect(transport.readerFinished.isCompleted, isTrue);
    },
  );
}

class _Attempt implements IpcConnectionAttempt {
  _Attempt(IpcMessageConnection transport) : ready = Future.value(transport);

  @override
  final Future<IpcMessageConnection> ready;

  @override
  void cancel() {}
}

class _PendingRead implements IpcMessageConnection {
  _PendingRead() {
    _stream = StreamController(
      onCancel: () async {
        // A byte-stream decoder may be awaiting the next partial frame.
        await closed.future;
        readerFinished.complete();
      },
    );
  }

  final closed = Completer<void>();
  final readerFinished = Completer<void>();
  late final StreamController<Object?> _stream;

  @override
  Stream<Object?> get messages => _stream.stream;

  @override
  void send(String message) {}

  @override
  Future<void> close() async {
    if (closed.isCompleted) return;
    closed.complete();
    unawaited(_stream.close());
  }
}
