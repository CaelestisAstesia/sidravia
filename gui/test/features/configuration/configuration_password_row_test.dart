import 'dart:ui' show Tristate;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/features/configuration/configuration_password_row.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

void main() {
  for (final width in [240.0, 360.0, 960.0]) {
    for (final scale in [1.0, 2.0]) {
      testWidgets(
        'password edit cancel and disabled conceal at $width/$scale',
        (tester) async {
          await tester.binding.setSurfaceSize(Size(width, 800));
          addTearDown(() => tester.binding.setSurfaceSize(null));
          final semantics = tester.ensureSemantics();
          try {
            final controller = TextEditingController();
            addTearDown(controller.dispose);
            var enabled = true;
            var cancelled = 0;
            var storageChanges = 0;
            var storage = ConfigurationPasswordStorage.keyring;
            late StateSetter update;
            await tester.pumpWidget(
              MaterialApp(
                theme: scale == 2.0 ? AppTheme.dark() : AppTheme.light(),
                home: StatefulBuilder(
                  builder: (context, setState) {
                    update = setState;
                    return MediaQuery(
                      data: MediaQuery.of(context)
                          .copyWith(textScaler: TextScaler.linear(scale)),
                      child: Scaffold(
                        body: SingleChildScrollView(
                          child: ConfigurationPasswordRow(
                            controller: controller,
                            credentialStored: true,
                            enabled: enabled,
                            storage: storage,
                            onStorageChanged: (value) => setState(() {
                              storageChanges++;
                              storage = value;
                            }),
                            onCancel: () => setState(() {
                              cancelled++;
                              storage = ConfigurationPasswordStorage.keyring;
                            }),
                          ),
                        ),
                      ),
                    );
                  },
                ),
              ),
            );
            expect(find.byType(TextField), findsNothing);
            expect(find.text('已保存密码'), findsOneWidget);
            expect(find.text('密码保存方式'), findsNothing);
            await tester.tap(find.text('更改'));
            await tester.pumpAndSettle();
            final field = find.byType(TextField);
            expect(tester.widget<TextField>(field).obscureText, isTrue);
            expect(
              tester.widget<TextField>(field).style?.fontSize,
              DesignMetrics.valueFont,
            );
            expect(find.text('系统密钥环'), findsOneWidget);
            final show = find.text('显示');
            final editor = find.descendant(
              of: field,
              matching: find.byType(EditableText),
            );
            final outline = InputDecorator.containerOf(tester.element(editor))!;
            expect(outline.size.height, greaterThanOrEqualTo(42));
            expect(
              outline.localToGlobal(outline.size.center(Offset.zero)).dy,
              closeTo(tester.getCenter(show).dy, 1),
            );
            final inputSemantics = tester.getSemantics(field);
            final showSemantics = tester.getSemantics(show);
            expect(showSemantics.id, isNot(inputSemantics.id));
            expect(
              showSemantics.getSemanticsData().flagsCollection.isButton,
              isTrue,
            );
            final reveal = Focus.of(tester.element(find.text('显示')));
            await tester.tap(field);
            await tester.pumpAndSettle();
            await tester.sendKeyEvent(LogicalKeyboardKey.tab);
            await tester.pumpAndSettle();
            expect(reveal.hasPrimaryFocus, isTrue);
            await tester.sendKeyEvent(LogicalKeyboardKey.enter);
            await tester.pumpAndSettle();
            expect(tester.widget<TextField>(field).obscureText, isFalse);
            expect(
              tester.widget<TextField>(field).style?.fontSize,
              DesignMetrics.valueFont,
            );
            await tester.sendKeyEvent(LogicalKeyboardKey.enter);
            await tester.pumpAndSettle();
            expect(tester.widget<TextField>(field).obscureText, isTrue);
            final toggle = find.byKey(
              const ValueKey('password-storage-switch'),
            );
            final cancel = find.text('取消更改');
            final title = find.text('密码保存方式');
            expect(cancel.hitTestable(), findsOneWidget);
            expect(toggle.hitTestable(), findsOneWidget);
            expect(
              tester.getRect(toggle).right,
              lessThan(tester.getRect(cancel).left),
            );
            expect(
              tester.getCenter(cancel).dy,
              closeTo(tester.getCenter(toggle).dy, 1),
            );
            if (width == 240 && scale == 2) {
              expect(
                tester.getRect(cancel).top,
                greaterThan(tester.getRect(title).bottom),
              );
            } else if (width == 960) {
              expect(
                tester.getRect(cancel).top,
                lessThan(tester.getRect(title).bottom),
              );
            }
            expect(
              tester
                  .getRect(
                    find.byKey(const ValueKey('password-storage-options')),
                  )
                  .top,
              greaterThanOrEqualTo(tester.getRect(field).bottom),
            );
            final decoration = tester.widget<TextField>(field).decoration!;
            expect(decoration.enabledBorder, isA<OutlineInputBorder>());
            expect(decoration.focusedBorder!.borderSide.width, 2);
            await tester.tap(field);
            await tester.pumpAndSettle();
            expect(
              tester
                  .widget<InputDecorator>(find.byType(InputDecorator))
                  .isFocused,
              isTrue,
            );
            expect(tester.widget<DesignSwitch>(toggle).value, isTrue);
            final switchNode = find.descendant(
              of: toggle,
              matching: find.byWidgetPredicate(
                (widget) =>
                    widget is Semantics && widget.properties.toggled != null,
              ),
            );
            final cancelSemantics = tester.getSemantics(cancel);
            final switchSemantics = tester.getSemantics(switchNode);
            expect(cancelSemantics.id, isNot(switchSemantics.id));
            expect(cancelSemantics.parent, isNot(same(switchSemantics)));
            expect(
              tester.getSemantics(switchNode).getSemanticsData().label,
              contains('使用系统密钥环'),
            );
            expect(
              tester
                  .getSemantics(switchNode)
                  .getSemanticsData()
                  .flagsCollection
                  .isToggled,
              Tristate.isTrue,
            );
            await tester.tap(toggle);
            await tester.pumpAndSettle();
            expect(storage, ConfigurationPasswordStorage.plaintext);
            expect(
              tester
                  .getSemantics(switchNode)
                  .getSemanticsData()
                  .flagsCollection
                  .isToggled,
              Tristate.isFalse,
            );
            expect(find.text('本地明文存储'), findsOneWidget);
            expect(tester.widget<DesignSwitch>(toggle).value, isFalse);

            final focus = Focus.of(
              tester.element(
                find
                    .descendant(of: toggle, matching: find.byType(Opacity))
                    .first,
              ),
            );
            for (var i = 0; i < 10 && !focus.hasPrimaryFocus; i++) {
              await tester.sendKeyEvent(LogicalKeyboardKey.tab);
              await tester.pumpAndSettle();
            }
            expect(focus.hasPrimaryFocus, isTrue);
            await tester.sendKeyEvent(LogicalKeyboardKey.tab);
            await tester.pumpAndSettle();
            expect(Focus.of(tester.element(cancel)).hasPrimaryFocus, isTrue);
            await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
            try {
              await tester.sendKeyEvent(LogicalKeyboardKey.tab);
            } finally {
              await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
            }
            await tester.pumpAndSettle();
            expect(focus.hasPrimaryFocus, isTrue);
            await tester.sendKeyEvent(LogicalKeyboardKey.space);
            await tester.pumpAndSettle();
            expect(storage, ConfigurationPasswordStorage.keyring);
            expect(find.text('系统密钥环'), findsOneWidget);
            await tester.tap(toggle);
            await tester.pumpAndSettle();
            await tester.enterText(field, 'new-fixture-only');
            expect(
              tester
                  .getSemantics(find.text('显示'))
                  .getSemanticsData()
                  .flagsCollection
                  .isButton,
              isTrue,
            );
            await tester.tap(find.byTooltip('显示密码'));
            await tester.pumpAndSettle();
            expect(tester.widget<TextField>(field).obscureText, isFalse);
            update(() => enabled = false);
            await tester.pumpAndSettle();
            expect(tester.widget<TextField>(field).obscureText, isTrue);
            expect(tester.widget<TextField>(field).enabled, isFalse);
            expect(tester.widget<DesignSwitch>(toggle).onChanged, isNull);
            expect(find.text('本地明文存储'), findsOneWidget);
            expect(controller.text, 'new-fixture-only');
            update(() => enabled = true);
            await tester.pumpAndSettle();
            expect(tester.widget<TextField>(field).obscureText, isTrue);
            final changesBeforeCancel = storageChanges;
            if (scale == 2) {
              final cancelFocus = Focus.of(tester.element(cancel));
              for (var i = 0; i < 10 && !cancelFocus.hasPrimaryFocus; i++) {
                await tester.sendKeyEvent(LogicalKeyboardKey.tab);
                await tester.pumpAndSettle();
              }
              expect(cancelFocus.hasPrimaryFocus, isTrue);
              await tester.sendKeyEvent(LogicalKeyboardKey.enter);
            } else {
              await tester.tap(cancel);
            }
            await tester.pumpAndSettle();
            expect(storageChanges, changesBeforeCancel);
            expect(controller.text, isEmpty);
            expect(cancelled, 1);
            expect(storage, ConfigurationPasswordStorage.keyring);
            expect(find.text('密码保存方式'), findsNothing);
            expect(find.byType(TextField), findsNothing);
            await tester.tap(find.text('更改'));
            await tester.pumpAndSettle();
            expect(tester.widget<TextField>(field).obscureText, isTrue);
            expect(controller.text, isEmpty);
            expect(tester.takeException(), isNull);
            await tester.pumpWidget(const SizedBox.shrink());
          } finally {
            semantics.dispose();
          }
        },
      );
    }
  }
}
