import 'dart:convert';
import 'dart:ffi';
import 'dart:io';

import 'package:ffi/ffi.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/ipc/service_status.dart';
import 'package:sidravia_gui/platform/ipc/windows_service_ipc.dart';

// AOT has no Flutter owner channel. Supply the same process FILETIME as the
// desktop runner to the installed bootstrap command.
String _ownerStart() {
  final kernel = DynamicLibrary.open('kernel32.dll');
  final current = kernel.lookupFunction<IntPtr Function(), int Function()>(
    'GetCurrentProcess',
  );
  final times = kernel
      .lookupFunction<
        Int32 Function(
          IntPtr,
          Pointer<Uint64>,
          Pointer<Uint64>,
          Pointer<Uint64>,
          Pointer<Uint64>,
        ),
        int Function(
          int,
          Pointer<Uint64>,
          Pointer<Uint64>,
          Pointer<Uint64>,
          Pointer<Uint64>,
        )
      >('GetProcessTimes');
  final data = calloc<Uint64>(4);
  try {
    if (times(current(), data, data + 1, data + 2, data + 3) == 0) {
      throw StateError('Missing process identity');
    }
    return data.value.toString();
  } finally {
    calloc.free(data);
  }
}

Future<void> main() async {
  if (!Platform.isWindows) exit(2);
  final executable = File(Platform.resolvedExecutable).parent.uri
      .resolve('sidraviad.exe')
      .toFilePath();
  final result = await Process.run(
    executable,
    ['gui', 'bootstrap', '--observe-only', '--owner-pid', '$pid'],
    environment: {'SIDRAVIA_DESKTOP_OWNER_START': _ownerStart()},
    stdoutEncoding: utf8,
  );
  if (result.exitCode != 0) throw StateError('Service bootstrap rejected');
  final boot = decodeGuiBootstrap(
    result.stdout as String,
    allowWindowsService: true,
  ).value;
  if (boot is! WindowsServiceBootstrap) {
    throw StateError('Invalid service bootstrap');
  }
  // A stale generation must be rejected by the installed relay even when
  // the legitimate service still owns exactly the same PID.
  final generation = boot.serviceGeneration;
  final stale =
      (generation.startsWith('0') ? '1' : '0') + generation.substring(1);
  final rejected = await Process.run(executable, [
    'gui',
    'service-stream',
    stale,
  ], stdoutEncoding: null);
  if (rejected.exitCode != 13 || (rejected.stdout as List<int>).isNotEmpty) {
    throw StateError('Service generation mismatch was not rejected');
  }
  final client = await connectWindowsServiceIpc(boot);
  try {
    await readServiceStatus(client, boot);
    final current = await readServiceStatus(client, boot);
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
