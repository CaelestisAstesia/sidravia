import 'dart:async';

/// Carries complete IPC messages after the platform has established trust.
abstract interface class IpcMessageConnection {
  Stream<Object?> get messages;

  /// Asynchronous send failures terminate or add an error to [messages].
  void send(String message);

  /// Releases pending I/O even if a messages reader is being canceled.
  Future<void> close();
}

abstract interface class IpcConnectionAttempt {
  Future<IpcMessageConnection> get ready;

  /// Cancels a pending attempt and completes [ready] with an error.
  void cancel();
}
