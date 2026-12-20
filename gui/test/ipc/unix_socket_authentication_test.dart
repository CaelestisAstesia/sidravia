import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/platform/ipc/unix_socket_authentication.dart';

void main() {
  test(
    'a server without a valid proof receives only a random challenge',
    () async {
      final sent = <String>[];
      const token = 'private-runtime-token';
      final accepted = await authenticateUnixSocket(
        buildId: 'fixture-build',
        token: token,
        send: sent.add,
        receive: () async =>
            '${List.filled(64, '1').join()}\n'
            '${List.filled(64, '0').join()}',
      );
      expect(accepted, isFalse);
      expect(sent, hasLength(1));
      expect(sent.single, matches(r'^sidravia-local-v2\n[0-9a-f]{64}$'));
      expect(sent.single, isNot(contains(token)));
    },
    skip: !Platform.isLinux,
  );
}
