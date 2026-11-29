// Separate process disk probe: no Flutter UI, IPC, daemon or credentials.
import 'dart:convert';
import 'dart:io';

import 'package:sidravia_gui/platform/settings/gui_settings_storage_io.dart';
import 'package:sidravia_gui/application/preferences/gui_settings.dart';

Future<void> main(List<String> args) async {
  if (args.first == '--layout') {
    final root = Directory(args[1]);
    await root.create(recursive: true);
    final executable =
        '${root.path}${Platform.pathSeparator}program${Platform.pathSeparator}Sidravia.exe';
    await File(executable).parent.create(recursive: true);
    final marker = File(
      '${File(executable).parent.path}${Platform.pathSeparator}sidravia.layout',
    );
    final records = <Map<String, String>>[];
    for (final portable in [false, true]) {
      await marker.writeAsString(
        portable
            ? 'sidravia-layout-v1 portable gui\n'
            : 'sidravia-layout-v1 installed\n',
      );
      for (final namespace in ['', 'review-isolated']) {
        final result = resolveWindowsGuiSettings(
          executable: executable,
          userConfigRoot: '${root.path}${Platform.pathSeparator}user-config',
          namespace: namespace,
          description: await marker.readAsString(),
        );
        records.add({
          'mode': result.mode,
          'namespace': result.namespace,
          'path': result.path,
          'platform': Platform.operatingSystem,
        });
      }
    }
    await marker.writeAsString('sidravia-layout-v2 installed\n');
    var rejected = false;
    try {
      resolveWindowsGuiSettings(
        executable: executable,
        userConfigRoot: root.path,
        description: await marker.readAsString(),
      );
    } on FormatException {
      rejected = true;
    }
    if (!rejected) throw StateError('Invalid layout incorrectly accepted');
    stdout.writeln(
      jsonEncode({'layouts': records, 'invalidDirectoryRejected': rejected}),
    );
    return;
  }
  final store = FileGuiSettingsStore(args[0]);
  final initial = await store.read();
  if (args.length > 1) {
    final diagnosticsExpanded = args.length > 2
        ? bool.parse(args[2])
        : initial?.diagnosticsExpanded ?? false;
    await store.save(
      GuiSettings(
        appearanceMode: GuiAppearanceMode.values.byName(args[1]),
        diagnosticsExpanded: diagnosticsExpanded,
        closeBehavior: args.length > 3
            ? GuiCloseBehavior.values.byName(args[3])
            : initial?.closeBehavior ?? GuiCloseBehavior.hideToTray,
        startHidden: args.length > 4
            ? bool.parse(args[4])
            : initial?.startHidden ?? false,
        announcementFrequency: args.length > 5
            ? GuiAnnouncementFrequency.values.byName(args[5])
            : initial?.announcementFrequency ??
                  GuiAnnouncementFrequency.dailyFirstConnection,
        hiddenAnnouncementBehavior: args.length > 6
            ? GuiHiddenAnnouncementBehavior.values.byName(args[6])
            : initial?.hiddenAnnouncementBehavior ??
                  GuiHiddenAnnouncementBehavior.notify,
        lastAutomaticAnnouncementDate: args.length > 7
            ? (args[7] == 'null' ? null : args[7])
            : initial?.lastAutomaticAnnouncementDate,
      ),
    );
  }
  final restored = await FileGuiSettingsStore(args[0]).read();
  stdout.writeln(
    jsonEncode({
      'pid': pid,
      'path': store.path,
      'initial': initial?.appearanceMode.name,
      'initialDiagnosticsExpanded': initial?.diagnosticsExpanded,
      'initialCloseBehavior': initial?.closeBehavior.name,
      'initialStartHidden': initial?.startHidden,
      'restored': restored?.appearanceMode.name,
      'restoredDiagnosticsExpanded': restored?.diagnosticsExpanded,
      'restoredCloseBehavior': restored?.closeBehavior.name,
      'restoredStartHidden': restored?.startHidden,
      'initialAnnouncementFrequency': initial?.announcementFrequency.name,
      'initialHiddenAnnouncementBehavior':
          initial?.hiddenAnnouncementBehavior.name,
      'initialLastAutomaticAnnouncementDate':
          initial?.lastAutomaticAnnouncementDate,
      'restoredAnnouncementFrequency': restored?.announcementFrequency.name,
      'restoredHiddenAnnouncementBehavior':
          restored?.hiddenAnnouncementBehavior.name,
      'restoredLastAutomaticAnnouncementDate':
          restored?.lastAutomaticAnnouncementDate,
      'platform': Platform.operatingSystem,
    }),
  );
}
