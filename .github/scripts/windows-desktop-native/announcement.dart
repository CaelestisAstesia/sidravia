// Only this acceptance executable calls the production native channel directly.
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

Future<void> main() async {
  final port = int.tryParse(
    Platform.environment['SIDRAVIA_ANNOUNCEMENT_PORT'] ?? '',
  );
  final namespace = Platform.environment['SIDRAVIA_ANNOUNCEMENT_NAMESPACE'];
  if (port == null || port < 1 || port > 65535 || namespace == null) exit(2);
  WidgetsFlutterBinding.ensureInitialized();
  runApp(const SizedBox.shrink());
  final response = await const MethodChannel('sidravia/announcements')
      .invokeMethod<String>('open', {
        'url': 'http://127.0.0.1:$port/original',
        'namespace': namespace,
        'clientWidth': 600,
        'clientHeight': 460,
      });
  if (response != 'opened') exit(1);
}
