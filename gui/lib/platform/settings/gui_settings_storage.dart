import 'dart:convert';

import 'package:flutter/services.dart';
import 'package:path_provider/path_provider.dart';
import 'package:sidravia_gui/preferences/gui_settings.dart';

import 'gui_settings_storage_stub.dart'
    if (dart.library.io) 'gui_settings_storage_io.dart'
    as platform;

Future<({GuiSettingsStore store, bool portable})> productionGuiSettings({
  String namespace = '',
}) async {
  final description = platform.usesDesktopLayoutDescription
      ? await const MethodChannel('sidravia/desktop')
            .invokeMethod<Uint8List>('readLayoutDescription')
      : null;
  return platform.createPlatformGuiSettingsStore(
    namespace: namespace,
    desktopDescription: description == null ? null : ascii.decode(description),
    privateDirectory: platform.needsPrivateGuiDirectory
        ? (await getApplicationSupportDirectory()).path
        : null,
  );
}

GuiSettingsStore isolatedDemoGuiSettingsStore(String directory) =>
    platform.createIsolatedGuiSettingsStore(directory);

class UnavailableGuiSettingsStore implements GuiSettingsStore {
  @override
  bool get persistent => true;
  @override
  Future<GuiSettings?> read() async =>
      throw StateError('GUI settings path unavailable');
  @override
  Future<void> save(GuiSettings settings) async =>
      throw StateError('GUI settings path unavailable');
}
