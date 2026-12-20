import 'package:sidravia_gui/preferences/gui_settings.dart';

bool get usesDesktopLayoutDescription => false;

bool get needsPrivateGuiDirectory => false;
({GuiSettingsStore store, bool portable}) createPlatformGuiSettingsStore({
  String namespace = '',
  String? privateDirectory,
  String? desktopDescription,
}) => throw UnsupportedError('File storage is unavailable');
GuiSettingsStore createIsolatedGuiSettingsStore(String directory) =>
    throw UnsupportedError('File storage is unavailable');
