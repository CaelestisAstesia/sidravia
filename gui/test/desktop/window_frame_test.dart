import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/window/sidravia_window_frame.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  final calls = <MethodCall>[];
  final native = File('native/frame_geometry.h').readAsStringSync();
  double nativeDimension(String name) {
    final match = RegExp(r'\b' + name + r'\s*=\s*([0-9]+(?:\.[0-9]+)?)\s*;')
        .firstMatch(native);
    return double.parse(match!.group(1)!);
  }

  final captionHeight = nativeDimension('kTop');
  final controlWidth = nativeDimension('kButtonWidth');
  final controlHeight = nativeDimension('kButtonHeight');
  final controlInset = nativeDimension('kButtonInset');
  final controlGap = nativeDimension('kButtonGap');
  setUp(() {
    calls.clear();
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(SidraviaWindowCommands.channel, (call) async {
          calls.add(call);
          return call.method == 'configureFrame'
              ? {'maximized': false, 'customFrame': true}
              : null;
        });
  });
  tearDown(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(SidraviaWindowCommands.channel, null);
  });
  testWidgets(
    'inactive caption keeps native geometry at fractional DPI',
    (tester) async {
      tester.view.devicePixelRatio = 1.5;
      tester.view.physicalSize = const Size(1440, 1080);
      addTearDown(tester.view.resetPhysicalSize);
      addTearDown(tester.view.resetDevicePixelRatio);
      await tester.pumpWidget(
        MaterialApp(
          theme: AppTheme.dark(),
          home: const SidraviaWindowFrame(child: SizedBox.expand()),
        ),
      );
      await tester.pumpAndSettle();
      final title = find.text('Sidravia');
      final rect = tester.getRect(title);
      final close = tester.getRect(find.byTooltip('关闭'));
      expect(rect.right, lessThan(164));
      for (final ratio in [1.0, 1.25, 1.5, 1.75, 2.0, 1.0]) {
        tester.view.devicePixelRatio = ratio;
        tester.view.physicalSize = const Size(960, 720) * ratio;
        await tester.pumpAndSettle();
        expect(tester.getRect(title), rect);
        expect(tester.getRect(find.byTooltip('关闭')), close);
        expect(
          tester.getSize(find.byKey(const ValueKey('window-top'))),
          Size(960, captionHeight),
        );
      }
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
      await tester.pump();
      expect(tester.getRect(title), rect);
      expect(tester.getRect(find.byTooltip('关闭')), close);
      final opacity = find
          .ancestor(of: title, matching: find.byType(Opacity))
          .first;
      expect(tester.widget<Opacity>(opacity).opacity, lessThan(1));
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
      await tester.pump();
      expect(tester.widget<Opacity>(opacity).opacity, 1);
    },
    variant: TargetPlatformVariant({
      TargetPlatform.windows,
      TargetPlatform.linux,
    }),
  );
  for (final platform in [
    TargetPlatform.windows,
    TargetPlatform.linux,
    TargetPlatform.macOS,
  ]) {
    for (final size in [
      const Size(360, 640),
      const Size(400, 690),
      const Size(960, 720),
    ]) {
      for (final dark in [false, true]) {
        testWidgets('frame constraints $platform dark=$dark size=$size', (
          tester,
        ) async {
          tester.view.devicePixelRatio = 1;
          addTearDown(tester.view.resetDevicePixelRatio);
          await tester.binding.setSurfaceSize(size);
          addTearDown(() => tester.binding.setSurfaceSize(null));
          await tester.pumpWidget(
            MaterialApp(
              theme: dark ? AppTheme.dark() : AppTheme.light(),
              home: const SidraviaWindowFrame(
                child: SizedBox.expand(key: ValueKey('business')),
              ),
            ),
          );
          await tester.pumpAndSettle();
          final r = tester.getRect(find.byKey(const ValueKey('business')));
          expect(
            r.top,
            (platform == TargetPlatform.windows ||
                    platform == TargetPlatform.linux)
                ? captionHeight
                : 0,
          );
          expect(
            r.height,
            (platform == TargetPlatform.windows ||
                    platform == TargetPlatform.linux)
                ? size.height - captionHeight
                : size.height,
          );
          expect(
            find.byTooltip('关闭'),
            (platform == TargetPlatform.windows ||
                    platform == TargetPlatform.linux)
                ? findsOneWidget
                : findsNothing,
          );
          if ((platform == TargetPlatform.windows ||
              platform == TargetPlatform.linux)) {
            expect(
              tester.getSize(find.byKey(const ValueKey('window-top'))).height,
              captionHeight,
            );
            final title = find.text('Sidravia');
            expect(title, findsOneWidget);
            expect(
              find.ancestor(of: title, matching: find.byType(IgnorePointer)),
              findsWidgets,
            );
            final titleRect = tester.getRect(title);
            if (size.width >= 760) {
              final logo = tester.getRect(find.byType(Image));
              expect(logo.left, 24);
              expect(logo.center.dy, titleRect.center.dy);
              expect(titleRect.left, logo.right + 8);
            } else {
              expect(titleRect.left, 24);
            }
            expect(
              titleRect.right,
              lessThan(tester.getRect(find.byTooltip('最小化')).left),
            );
            for (final label in ['最小化', '最大化', '关闭']) {
              expect(
                titleRect.center.dy,
                tester.getRect(find.byTooltip(label)).center.dy,
              );
              final button = find.ancestor(
                of: find.byTooltip(label),
                matching: find.byType(TextButton),
              );
              expect(tester.getSize(button), Size(controlWidth, controlHeight));
              expect(tester.getRect(button).top, controlInset);
              expect(
                tester.getRect(button).right,
                size.width -
                    controlInset -
                    ['最小化', '最大化', '关闭'].reversed.toList().indexOf(label) *
                        (controlWidth + controlGap),
              );
              await tester.tap(find.byTooltip(label));
              await tester.pump();
            }
            expect(
              calls.map((c) => c.method),
              containsAllInOrder([
                'configureFrame',
                'minimize',
                'toggleMaximize',
                'close',
              ]),
            );
          } else {
            expect(find.text('Sidravia'), findsNothing);
            expect(find.byKey(const ValueKey('window-outline')), findsNothing);
            expect(calls, isEmpty);
          }
        }, variant: TargetPlatformVariant({platform}));
      }
    }
  }
  testWidgets(
    'native external state event controls restore; failures visible',
    (tester) async {
      await tester.pumpWidget(
        MaterialApp(home: const SidraviaWindowFrame(child: SizedBox.expand())),
      );
      await tester.pumpAndSettle();
      await tester.binding.defaultBinaryMessenger.handlePlatformMessage(
        'sidravia/window',
        const StandardMethodCodec().encodeMethodCall(
          const MethodCall('stateChanged', {
            'maximized': true,
            'maximizeHovered': true,
          }),
        ),
        (_) {},
      );
      await tester.pump();
      expect(find.byTooltip('还原'), findsOneWidget);
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(
            SidraviaWindowCommands.channel,
            (_) async => throw PlatformException(
              code: 'window_unavailable',
              message: '不可用',
            ),
          );
      await tester.tap(find.byTooltip('最小化'));
      await tester.pumpAndSettle();
      expect(find.text('窗口操作失败：不可用'), findsOneWidget);
      expect(find.byTooltip('还原'), findsOneWidget);
    },
    variant: TargetPlatformVariant({
      TargetPlatform.windows,
      TargetPlatform.linux,
    }),
  );
  testWidgets(
    'root dialog covers frame and centers whole window; Escape restores hit testing',
    (tester) async {
      await tester.binding.setSurfaceSize(const Size(400, 690));
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.pumpWidget(
        MaterialApp(
          navigatorObservers: [SidraviaWindowObserver()],
          home: SidraviaWindowFrame(
            child: Builder(
              builder: (context) => Center(
                child: TextButton(
                  onPressed: () => showDialog<void>(
                    context: context,
                    builder: (_) => const Dialog(
                      child: SizedBox(
                        width: 300,
                        height: 360,
                        key: ValueKey('panel'),
                      ),
                    ),
                  ),
                  child: const Text('弹窗'),
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('弹窗'));
      await tester.pumpAndSettle();
      expect(
        tester.getRect(find.byKey(const ValueKey('panel'))).center.dy,
        345,
      );
      expect(
        calls.where((c) => c.method == 'setModalBlocked').last.arguments,
        true,
      );
      final commandsBefore = calls.where((c) => c.method == 'close').length;
      await tester.tapAt(tester.getCenter(find.byTooltip('关闭')));
      await tester.pumpAndSettle();
      expect(
        calls.where((c) => c.method == 'close'),
        hasLength(commandsBefore),
      );
      // Barrier tap may dismiss; reopen to prove Escape also releases native blocking.
      if (find.byKey(const ValueKey('panel')).evaluate().isEmpty) {
        await tester.tap(find.text('弹窗'));
        await tester.pumpAndSettle();
      }
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('panel')), findsNothing);
      expect(
        calls.where((c) => c.method == 'setModalBlocked').last.arguments,
        false,
      );
    },
    variant: TargetPlatformVariant({
      TargetPlatform.windows,
      TargetPlatform.linux,
    }),
  );
  testWidgets(
    'keyboard activates frame controls',
    (tester) async {
      await tester.pumpWidget(
        const MaterialApp(home: SidraviaWindowFrame(child: SizedBox.expand())),
      );
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.tab);
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(calls.map((c) => c.method), contains('minimize'));
    },
    variant: TargetPlatformVariant({
      TargetPlatform.windows,
      TargetPlatform.linux,
    }),
  );

  testWidgets(
    'configure failure keeps native caption fallback without duplicate controls',
    (tester) async {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(SidraviaWindowCommands.channel, (
            call,
          ) async {
            if (call.method == 'configureFrame') {
              throw PlatformException(code: 'failed', message: '不可用');
            }
            return null;
          });
      await tester.pumpWidget(
        const MaterialApp(
          home: SidraviaWindowFrame(
            child: SizedBox.expand(key: ValueKey('content')),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('content')), findsOneWidget);
      expect(find.byKey(const ValueKey('window-top')), findsNothing);
      expect(find.byTooltip('关闭'), findsNothing);
      expect(find.text('Sidravia'), findsNothing);
      expect(find.text('窗口初始化失败：不可用'), findsOneWidget);
    },
    variant: TargetPlatformVariant({
      TargetPlatform.windows,
      TargetPlatform.linux,
    }),
  );

  testWidgets(
    'DWM theme failures remain visible in native fallback',
    (tester) async {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(SidraviaWindowCommands.channel, (
            call,
          ) async {
            if (call.method == 'setDarkMode') {
              throw PlatformException(code: 'window_unavailable');
            }
            return {'customFrame': false};
          });
      await tester.pumpWidget(
        const MaterialApp(home: SidraviaWindowFrame(child: SizedBox.expand())),
      );
      await tester.pumpAndSettle();
      expect(find.textContaining('窗口主题更新失败'), findsOneWidget);
      expect(find.byTooltip('关闭'), findsNothing);
    },
    variant: TargetPlatformVariant({
      TargetPlatform.windows,
      TargetPlatform.linux,
    }),
  );

  testWidgets('missing plugin preview requires explicit Windows override', (
    tester,
  ) async {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(
          SidraviaWindowCommands.channel,
          (_) async => throw MissingPluginException(),
        );
    await tester.pumpWidget(
      const MaterialApp(
        home: SidraviaWindowFrame(
          platform: TargetPlatform.windows,
          child: SizedBox.expand(),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('window-top')), findsOneWidget);
    expect(find.text('当前环境没有桌面窗口控制'), findsOneWidget);
  });
}
