import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/preferences/gui_settings.dart';

void main() {
  test('renderer defaults on in legacy preferences and is strictly typed', () {
    final current = jsonDecode(
      encodeGuiSettings(const GuiSettings(hardwareAcceleration: false)),
    ) as Map<String, dynamic>;
    expect(
      decodeGuiSettings(jsonEncode(current)).hardwareAcceleration,
      isFalse,
    );
    for (final bad in [null, 0, 'false']) {
      expect(
        () => decodeGuiSettings(
          jsonEncode({...current, 'hardwareAcceleration': bad}),
        ),
        throwsFormatException,
      );
    }
    current.remove('hardwareAcceleration');
    for (final version in [8, 7, 6]) {
      current['schemaVersion'] = version;
      if (version == 7) {
        current.remove('palette');
        current.remove('reduceMotion');
      }
      if (version == 6) current.remove('startBackend');
      expect(
        decodeGuiSettings(jsonEncode(current)).hardwareAcceleration,
        isTrue,
      );
    }
  });
  test('palettes round trip independently of appearance and motion', () {
    for (final palette in GuiPalette.values) {
      for (final mode in GuiAppearanceMode.values) {
        for (final motion in [true, false]) {
          final encoded = encodeGuiSettings(
            GuiSettings(
              palette: palette,
              appearanceMode: mode,
              reduceMotion: motion,
            ),
          );
          final decoded = decodeGuiSettings(encoded);
          expect(decoded.palette, palette);
          expect(decoded.appearanceMode, mode);
          expect(decoded.reduceMotion, motion);
        }
      }
    }
    final base = jsonDecode(
      encodeGuiSettings(const GuiSettings(palette: GuiPalette.iris)),
    ) as Map;
    for (final bad in [
      {'palette': 'unknown'},
      {'reduceMotion': 1},
      {'extra': 0},
    ]) {
      expect(
        () => decodeGuiSettings(jsonEncode({...base, ...bad})),
        throwsFormatException,
      );
    }
  });
  test('old settings migrate to abnormal without losing fields', () {
    for (var schema = 1; schema <= 5; schema++) {
      final fields = <String, Object?>{
        'schemaVersion': schema,
        'appearanceMode': 'dark',
        if (schema >= 2) 'diagnosticsExpanded': true,
        if (schema >= 3) ...{'closeBehavior': 'exit', 'startHidden': true},
        if (schema >= 4) ...{
          'announcementFrequency': 'everyConnection',
          'hiddenAnnouncementBehavior': 'onRestore',
          'lastAutomaticAnnouncementDate': '2026-10-12',
        },
        if (schema == 5) 'logLevel': 'debug',
      };
      final migrated = decodeGuiSettings(jsonEncode(fields));
      expect(
        migrated.notificationMode,
        GuiNotificationMode.abnormal,
        reason: 'schema $schema',
      );
      expect(migrated.appearanceMode, GuiAppearanceMode.dark);
      if (schema >= 4) {
        expect(
          migrated.announcementFrequency,
          GuiAnnouncementFrequency.everyConnection,
        );
        expect(migrated.lastAutomaticAnnouncementDate, '2026-10-12');
      }
      if (schema == 5) expect(migrated.logLevel, 'debug');
    }
  });
  test('schema9 roundtrip accepts only exact typed modes', () {
    for (final mode in GuiNotificationMode.values) {
      final encoded = encodeGuiSettings(GuiSettings(notificationMode: mode));
      expect(jsonDecode(encoded)['schemaVersion'], 9);
      expect(decodeGuiSettings(encoded).notificationMode, mode);
    }
    final base = jsonDecode(
      encodeGuiSettings(const GuiSettings()),
    ) as Map<String, dynamic>;
    for (final invalid in [
      null,
      1,
      true,
      'errors',
      '',
      ['all'],
    ]) {
      expect(
        () => decodeGuiSettings(
          jsonEncode({...base, 'notificationMode': invalid}),
        ),
        throwsFormatException,
      );
    }
  });
}
