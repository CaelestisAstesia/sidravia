part of 'message_ipc_client.dart';

class _BusinessQuery implements BusinessQuery {
  _BusinessQuery(
    IpcConnectionAttempt Function() open,
    String sessionId,
    Duration timeout,
  ) : _attempt = open() {
    _work = _run(open, sessionId, timeout);
    _result = Future.any([_work, _cancelled.future]);
  }
  late final Future<BusinessSnapshot> _result, _work;
  MessageIpcClient? _client;
  bool _canceled = false;
  Future<void>? _canceling;
  final _cancelled = Completer<BusinessSnapshot>();
  @override
  Future<BusinessSnapshot> get result => _result;
  final IpcConnectionAttempt _attempt;

  Future<BusinessSnapshot> _run(
    IpcConnectionAttempt Function() open,
    String sessionId,
    Duration timeout,
  ) async {
    try {
      final client = await MessageIpcClient._connect(_attempt, open, timeout);
      _client = client;
      try {
        if (_canceled) throw const IpcTransportException('ipc_canceled');
        return await client._call(
          'session.business.get',
          {'sessionId': sessionId},
          decodeBusiness,
          decodeValue: decodeBusinessValue,
        );
      } finally {
        await client.close();
      }
    } on IpcRequestFailure {
      rethrow;
    } on IpcProtocolException {
      rethrow;
    } on IpcTransportException catch (error) {
      if (error.code == 'ipc_handshake_failed') {
        throw const IpcTransportException('ipc_connection_failed');
      }
      rethrow;
    } on Object {
      throw const IpcTransportException('ipc_connection_failed');
    }
  }

  @override
  Future<void> cancel() {
    if (_canceling != null) return _canceling!;
    _canceled = true;
    _attempt.cancel();
    if (!_cancelled.isCompleted) {
      _cancelled.completeError(const IpcTransportException('ipc_canceled'));
    }
    return _canceling = () async {
      await _client?.close();
      try {
        await _work;
      } on Object {
        /* Request result owns its safe error. */
      }
    }();
  }
}
