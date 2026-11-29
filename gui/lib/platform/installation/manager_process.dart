import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import '../integration_failure.dart';

/// Owns the child processes used by one installation manager.
class ManagerProcess {
  static const _outputLimit = 64 * 1024;
  static const _cleanupTimeout = Duration(seconds: 2);

  final _operations = <Completer<void>, Future<({int code, String output})>>{};
  Future<void>? _closing;

  Future<({int code, String output})> run(
    String executable,
    List<String> args, {
    required Duration timeout,
    Duration terminationGrace = Duration.zero,
    Map<String, String>? environment,
  }) async {
    if (_closing != null) {
      throw const IntegrationFailure('维护操作已取消。');
    }
    final cancellation = Completer<void>();
    final operation = _invoke(
      executable,
      args,
      environment,
      timeout,
      terminationGrace,
      cancellation.future,
    );
    _operations[cancellation] = operation;
    try {
      return await operation;
    } finally {
      _operations.remove(cancellation);
    }
  }

  Future<void> close() => _closing ??= _cancelOperations();

  Future<void> _cancelOperations() async {
    final active = _operations.entries.toList();
    for (final operation in active) {
      operation.key.complete();
    }
    await Future.wait(
      active.map((operation) async {
        try {
          await operation.value;
        } on IntegrationFailure {
          // The operation's caller receives its result.
        }
      }),
    );
  }

  Future<({int code, String output})> _invoke(
    String executable,
    List<String> args,
    Map<String, String>? environment,
    Duration timeout,
    Duration terminationGrace,
    Future<void> cancellation,
  ) async {
    Process? child;
    StreamIterator<List<int>>? stdout;
    StreamIterator<List<int>>? stderr;
    Future<int>? exit;
    var exited = false;
    try {
      child = await Process.start(
        executable,
        args,
        environment: environment,
        includeParentEnvironment: environment == null,
      );
      stdout = StreamIterator(child.stdout);
      stderr = StreamIterator(child.stderr);
      exit = child.exitCode.then((code) {
        exited = true;
        return code;
      });
      final output = BytesBuilder(copy: false);
      final overflow = Completer<void>();
      await Future.any<void>([
        cancellation.then<void>((_) {
          throw const IntegrationFailure('维护操作已取消。');
        }),
        overflow.future.then<void>((_) {
          throw const IntegrationFailure('维护工具返回了过大的结果。');
        }),
        Future.wait<void>([
          exit.then<void>((_) {}),
          child.stdin.close().then<void>((_) {}),
          _read(stdout, overflow, output: output),
          _read(stderr, overflow),
        ], eagerError: true),
      ]).timeout(
        timeout,
        onTimeout: () => throw const IntegrationFailure('维护操作超时，请刷新状态。'),
      );
      return (code: await exit, output: utf8.decode(output.takeBytes()));
    } on IntegrationFailure {
      rethrow;
    } on Object {
      throw const IntegrationFailure('无法运行维护工具，请检查安装是否完整。');
    } finally {
      if (!exited && child != null) {
        child.kill();
        if (terminationGrace > Duration.zero && exit != null) {
          try {
            await exit.timeout(terminationGrace);
          } on TimeoutException {
            if (!exited) child.kill(ProcessSignal.sigkill);
          }
        }
      }
      try {
        await Future.wait<void>([
          if (stdout != null) stdout.cancel(),
          if (stderr != null) stderr.cancel(),
          if (exit != null) exit.then<void>((_) {}),
        ]).timeout(_cleanupTimeout);
      } on Object {
        // Cleanup must preserve the caller's result and remain bounded.
      }
    }
  }

  Future<void> _read(
    StreamIterator<List<int>> stream,
    Completer<void> overflow, {
    BytesBuilder? output,
  }) async {
    var remaining = _outputLimit;
    while (await stream.moveNext()) {
      final chunk = stream.current;
      if (chunk.length > remaining) {
        if (!overflow.isCompleted) overflow.complete();
        remaining = 0;
        // Keep draining so a terminating manager can finish its transaction.
        continue;
      }
      remaining -= chunk.length;
      output?.add(chunk);
    }
  }
}
