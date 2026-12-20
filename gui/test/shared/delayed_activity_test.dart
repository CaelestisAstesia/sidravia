import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/preferences/gui_preferences.dart';
import 'package:sidravia_gui/shared/widgets/delayed_activity.dart';

void main() {
  testWidgets('short, cancelled and completed waits never leave a ring', (
    t,
  ) async {
    final ring = find.byType(CircularProgressIndicator);
    final button = find.byType(OutlinedButton);
    Future<void> show(bool active, {bool reduce = false}) => t.pumpWidget(
      MaterialApp(
        home: MediaQuery(
          data: MediaQueryData(disableAnimations: reduce),
          child: Center(
            child: OutlinedButton(
              onPressed: active ? null : () {},
              child: DelayedActivity(active: active, child: const Text('检查更新')),
            ),
          ),
        ),
      ),
    );
    await show(false);
    final size = t.getSize(button);
    await show(true);
    await t.pump(const Duration(milliseconds: 299));
    expect(ring, findsNothing);
    await show(false);
    await t.pump(const Duration(milliseconds: 500));
    expect(ring, findsNothing);
    await show(true);
    await t.pump(const Duration(milliseconds: 300));
    expect(ring, findsOneWidget);
    expect(t.getSize(button), size);
    await show(true, reduce: true);
    expect(ring, findsNothing);
    expect(find.text('检查更新'), findsOneWidget);
    await show(true);
    expect(ring, findsOneWidget);
    await show(false);
    expect(ring, findsNothing);
    await show(true);
    await t.pumpWidget(const SizedBox.shrink());
    await t.pump(const Duration(seconds: 1));
    expect(t.takeException(), isNull);
  });

  testWidgets('manual reduced motion and cancel label remain effective', (
    t,
  ) async {
    final prefs = GuiPreferences();
    await prefs.initialize();
    await t.pumpWidget(
      GuiPreferencesScope(
        appearance: prefs,
        child: const MaterialApp(
          home: Center(
            child: DelayedActivity(
              active: true,
              beside: true,
              child: Text('取消连接'),
            ),
          ),
        ),
      ),
    );
    await t.pump(const Duration(milliseconds: 301));
    expect(find.byType(CircularProgressIndicator), findsOneWidget);
    expect(find.text('取消连接'), findsOneWidget);
    prefs.reduceMotion = true;
    await t.pump();
    expect(find.byType(CircularProgressIndicator), findsNothing);
    expect(find.text('取消连接'), findsOneWidget);
    await t.pumpWidget(const SizedBox.shrink());
    await prefs.settled;
    prefs.dispose();
  });
}
