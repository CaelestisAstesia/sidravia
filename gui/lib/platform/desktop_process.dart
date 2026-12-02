import 'dart:io';

import 'package:flutter/services.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';

typedef DesktopOwnerIdentity = ({int pid, String start});

Future<DesktopOwnerIdentity> nativeDesktopOwnerIdentity() async {
  final value = await const MethodChannel(desktopPresenceChannelName)
      .invokeMapMethod<String, Object?>('getOwnerIdentity');
  final pid = value?['pid'];
  final start = value?['start'];
  if (pid is! int ||
      pid <= 0 ||
      start is! String ||
      !RegExp(r'^[1-9][0-9]*$').hasMatch(start)) {
    throw const FormatException('Desktop process identity unavailable.');
  }
  return (pid: pid, start: start);
}

abstract interface class GuiBootstrapProcess {
  Stream<List<int>> get stdout;
  Stream<List<int>> get stderr;
  Future<int> get exitCode;
  bool kill();
}

typedef GuiBootstrapLauncher = Future<GuiBootstrapProcess> Function(
  String executable,
  List<String> arguments,
);

class SystemDesktopProcess implements GuiBootstrapProcess {
  SystemDesktopProcess(this.value);
  final Process value;
  @override
  Stream<List<int>> get stdout => value.stdout;
  @override
  Stream<List<int>> get stderr => value.stderr;
  @override
  Future<int> get exitCode => value.exitCode;
  @override
  bool kill() => value.kill();
}

String desktopCtlPath(String executable, {required bool windows}) =>
    '${File(executable).parent.path}${Platform.pathSeparator}sidraviactl${windows ? '.exe' : ''}';

String desktopDaemonPath(String executable, {required bool windows}) =>
    '${File(executable).parent.path}${Platform.pathSeparator}sidraviad${windows ? '.exe' : ''}';
