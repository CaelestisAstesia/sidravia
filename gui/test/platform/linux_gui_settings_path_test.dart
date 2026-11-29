import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/platform/settings/gui_settings_storage_io.dart';

void main() {
  group('Linux product paths', () {
    test('packaged preferences follow the executable root and namespace', () {
      final location = resolveLinuxGuiSettings(
        executable: '/tmp/app/sidravia_gui',
        environment: {'HOME': '/tmp/home'},
        namespace: 'fixture',
        description: 'sidravia-layout-v1 portable gui\n',
      );
      expect(location.path, '/tmp/app/namespaces/fixture/gui-settings.json');
    });
  }, skip: !Platform.isLinux);
}
