import 'package:flutter/foundation.dart';

import 'dart:io';

import 'package:sidravia_gui/bootstrap/android_gui_bootstrap.dart';
import 'package:sidravia_gui/bootstrap/android_ipc_connection.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/bootstrap/process_gui_bootstrap.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';
import 'package:sidravia_gui/ipc/web_socket_ipc_client.dart';
import 'package:sidravia_gui/platform/ipc/unix_socket_ipc.dart';
import 'package:sidravia_gui/platform/ipc/windows_service_ipc.dart';

bool supportsNativeWindowFrame(TargetPlatform platform) =>
    !kIsWeb &&
    (platform == TargetPlatform.windows || platform == TargetPlatform.linux);

enum SidraviaPlatformKind { windows, linux, android, ios, other }

/// The small composition boundary between shared Flutter application code and
/// operating-system behavior.
///
/// The first version keeps Windows behavior intact. Other targets receive
/// explicit adapters so adding mobile or Linux support later does not require
/// changing GuiController, IPC models, or feature pages.
class SidraviaPlatform {
  const SidraviaPlatform({
    required this.kind,
    required this.bootstrapper,
    required this.desktopPresence,
  });

  final SidraviaPlatformKind kind;
  final GuiBootstrapper bootstrapper;
  final DesktopPresence desktopPresence;

  Future<SidraviaIpcClient> connectIpc(GuiBootstrap bootstrap) {
    if (bootstrap is WindowsServiceBootstrap) {
      if (kind != SidraviaPlatformKind.windows) {
        return Future.error(
          const FormatException('Unexpected service platform'),
        );
      }
      return connectWindowsServiceIpc(bootstrap);
    }
    if (kind == SidraviaPlatformKind.android) {
      return connectAndroidIpc(bootstrap);
    }
    if (kind == SidraviaPlatformKind.linux) {
      if (!Platform.isLinux ||
          bootstrap is! ApplicationBootstrap ||
          bootstrap.endpoint.scheme != 'unix') {
        return Future.error(const FormatException('Expected Unix socket'));
      }
      return connectUnixSocketIpc(bootstrap);
    }
    return connectWebSocketIpc(bootstrap);
  }

  bool get supportsDesktopPresence =>
      kind == SidraviaPlatformKind.windows ||
      kind == SidraviaPlatformKind.linux;

  bool get supportsLocalBootstrap =>
      (kind == SidraviaPlatformKind.windows ||
          kind == SidraviaPlatformKind.linux) &&
      bootstrapper is ProcessGuiBootstrap;

  factory SidraviaPlatform.detect({String namespace = ''}) {
    if (Platform.isWindows || Platform.isLinux) {
      return SidraviaPlatform(
        kind: Platform.isWindows
            ? SidraviaPlatformKind.windows
            : SidraviaPlatformKind.linux,
        bootstrapper: ProcessGuiBootstrap(),
        desktopPresence: DesktopPresence(namespace: namespace),
      );
    }
    if (Platform.isAndroid) {
      return SidraviaPlatform(
        kind: SidraviaPlatformKind.android,
        bootstrapper: const AndroidGuiBootstrap(),
        desktopPresence: DesktopPresence.disabled(),
      );
    }
    if (Platform.isIOS) {
      return SidraviaPlatform(
        kind: SidraviaPlatformKind.ios,
        bootstrapper: const UnsupportedGuiBootstrapper(),
        desktopPresence: DesktopPresence.disabled(),
      );
    }
    return SidraviaPlatform(
      kind: SidraviaPlatformKind.other,
      bootstrapper: const UnsupportedGuiBootstrapper(),
      desktopPresence: DesktopPresence.disabled(),
    );
  }

  /// Creates deterministic platform bundles for unit tests without changing
  /// the host platform detected by dart:io.
  factory SidraviaPlatform.forKind(SidraviaPlatformKind kind) {
    if (kind == SidraviaPlatformKind.windows) {
      return SidraviaPlatform(
        kind: SidraviaPlatformKind.windows,
        bootstrapper: const UnsupportedGuiBootstrapper(),
        desktopPresence: DesktopPresence.disabled(),
      );
    }
    return SidraviaPlatform(
      kind: kind,
      bootstrapper: const UnsupportedGuiBootstrapper(),
      desktopPresence: DesktopPresence.disabled(),
    );
  }
}
