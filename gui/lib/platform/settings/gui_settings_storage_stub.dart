import 'package:sidravia_gui/application/preferences/gui_settings.dart';

bool get usesDesktopLayoutDescription => false;

bool get needsPrivateGuiDirectory => false;
GuiSettingsStore createPlatformGuiSettingsStore({
  String namespace = '',
  String? privateDirectory,
  String? desktopDescription,
}) => throw UnsupportedError('File storage is unavailable');
GuiSettingsStore createIsolatedGuiSettingsStore(String directory) =>
    throw UnsupportedError('File storage is unavailable');
