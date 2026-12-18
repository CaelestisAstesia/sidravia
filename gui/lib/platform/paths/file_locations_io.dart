import 'dart:io';

import '../desktop_process.dart';
import '../installation/manager_process.dart';

bool get supported => Platform.isLinux || Platform.isWindows;
Future<String> queryLocations(List<String> args) async {
  final process = ManagerProcess();
  try {
    final result = await process.run(
      desktopCtlPath(Platform.resolvedExecutable, windows: Platform.isWindows),
      args,
      timeout: const Duration(seconds: 8),
    );
    if (result.code != 0) throw const FileSystemException();
    return result.output;
  } finally {
    await process.close();
  }
}
