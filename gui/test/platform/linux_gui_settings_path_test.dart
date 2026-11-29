import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/platform/settings/gui_settings_storage_io.dart';

void main() {
  group('Linux product paths', () {
    test('packaged settings use root marker and existing namespace data', () {
      final inspected = <String>[];
      final location = resolveLinuxGuiSettings(
        executable: '/tmp/app/gui-runtime/sidravia_gui',
        environment: {'HOME': '/tmp/home'},
        namespace: 'fixture',
        readDescription: (path) {
          inspected.add(path);
          return 'sidravia-layout-v1 portable gui\n';
        },
      );
      expect(inspected, ['/tmp/app/gui-runtime/sidravia.layout']);
      expect(
        location.path,
        '/tmp/app/gui-runtime/namespaces/fixture/gui-settings.json',
      );
    });
  }, skip: !Platform.isLinux);
}
