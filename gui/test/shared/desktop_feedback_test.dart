import 'package:flutter/gestures.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:sidravia_gui/shared/widgets/design_controls.dart';
import 'package:sidravia_gui/shared/widgets/design_ink.dart';

void main() {
  for (final dark in [false, true]) {
    testWidgets(
      'desktop feedback preserves switch bounds and activation, dark=$dark',
      (tester) async {
        final theme = dark ? AppTheme.dark() : AppTheme.light();
        final changes = <bool>[];
        await tester.pumpWidget(
          MaterialApp(
            theme: theme,
            home: Scaffold(
              body: Center(
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    DesignSwitch(
                      value: true,
                      label: '启用',
                      onChanged: changes.add,
                    ),
                    const SizedBox(width: 16),
                    const DesignSwitch(
                      value: false,
                      label: '停用',
                      onChanged: null,
                    ),
                    const SizedBox(width: 16),
                    OutlinedButton(onPressed: () {}, child: const Text('取消')),
                  ],
                ),
              ),
            ),
          ),
        );
        final control = find.byType(DesignSwitch).first;
        final bounds = tester.getRect(control);
        BoxDecoration layer(int i) =>
            tester
                    .widget<DecoratedBox>(
                      find
                          .descendant(
                            of: find.byType(DesignInk).at(i),
                            matching: find.byWidgetPredicate(
                              (w) =>
                                  w is DecoratedBox &&
                                  w.position == DecorationPosition.foreground,
                            ),
                          )
                          .first,
                    )
                    .decoration
                as BoxDecoration;
        final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
        await mouse.addPointer(location: Offset.zero);
        await mouse.moveTo(bounds.center);
        await tester.pumpAndSettle();
        final hover = layer(0).color!;
        await mouse.down(bounds.center);
        await tester.pump(const Duration(milliseconds: 150));
        expect(layer(0).color!.a, greaterThan(hover.a));
        expect(tester.getRect(control), bounds);
        await mouse.up();
        await mouse.moveTo(tester.getCenter(find.byType(DesignSwitch).last));
        await tester.pumpAndSettle();
        expect(layer(1).color, isNull);
        await mouse.removePointer();
        await tester.sendKeyEvent(LogicalKeyboardKey.tab);
        await tester.pumpAndSettle();
        expect(
          layer(0).border,
          Border.all(color: theme.colorScheme.onPrimary, width: 2),
        );
        expect(tester.getRect(control), bounds);
        await tester.sendKeyEvent(LogicalKeyboardKey.space);
        await tester.pumpAndSettle();
        expect(changes, [false, false]);
        await tester.sendKeyEvent(LogicalKeyboardKey.tab);
        await tester.pumpAndSettle();
        expect(layer(0).border, isNull);
        final button = tester.widget<Material>(
          find
              .descendant(
                of: find.byType(OutlinedButton),
                matching: find.byType(Material),
              )
              .first,
        );
        expect(
          (button.shape! as OutlinedBorder).side,
          BorderSide(color: theme.colorScheme.primary, width: 2),
        );
      },
      variant: TargetPlatformVariant({
        TargetPlatform.linux,
        TargetPlatform.windows,
      }),
    );
  }
}
