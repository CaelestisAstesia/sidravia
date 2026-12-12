import 'dart:convert';
import 'dart:io';

import 'package:sidravia_gui/platform/ipc/windows_service_ipc.dart';

Future<void> main() async {
  if (!Platform.isWindows) exit(2);
  final client = await connectWindowsServiceIpc();
  try {
    final first = await client.daemonStatus();
    final current = await client.daemonStatus();
    if (first.pid <= 0 ||
        first.mode != 'windows_service' ||
        first.status != 'running' ||
        current.pid != first.pid ||
        current.mode != first.mode ||
        current.status != first.status ||
        current.buildId != first.buildId ||
        current.productVersion != first.productVersion) {
      throw StateError('Inconsistent Windows service identity');
    }
    stdout.writeln(
      jsonEncode({
        'pid': current.pid,
        'mode': current.mode,
        'status': current.status,
        'buildId': current.buildId,
        'productVersion': current.productVersion,
      }),
    );
  } finally {
    await client.close();
  }
}
