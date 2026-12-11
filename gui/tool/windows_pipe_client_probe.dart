import 'dart:convert';
import 'dart:io';

import 'package:sidravia_gui/ipc/state_models.dart';
import 'package:sidravia_gui/platform/ipc/windows_pipe_probe.dart';

Future<void> main() async {
  final ipc = await connectWindowsPipeProbe();
  late final Map<String, Object> result;
  try {
    final first = await ipc.daemonStatus();
    if (first.mode != 'windows_service' || first.status != 'running') {
      throw StateError('unexpected typed Windows service status');
    }
    final subscription = await ipc.subscribeStateEvents();
    try {
      final event = await subscription.events.first.timeout(
        const Duration(seconds: 4),
      );
      if (event is! SessionRemoved ||
          event.sessionId != 'session-of-readonly-pipe-probe') {
        throw StateError('unexpected Windows pipe subscription event');
      }
    } finally {
      await subscription.close();
    }
    final after = await ipc.daemonStatus();
    if (after.pid != first.pid || after.buildId != first.buildId) {
      throw StateError('the subscription changed the status generation');
    }
    result = {
      'pid': first.pid,
      'mode': first.mode,
      'subscription': 'session_removed',
      'released': true,
    };
  } finally {
    await ipc.close();
  }
  stdout.writeln(jsonEncode(result));
}
