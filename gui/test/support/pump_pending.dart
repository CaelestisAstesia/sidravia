import 'package:flutter_test/flutter_test.dart';

/// Advance finite transitions without waiting for an indeterminate ring to stop.
Future<void> pumpPending(WidgetTester tester) async {
  for (var frame = 0; frame < 7; frame++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}
