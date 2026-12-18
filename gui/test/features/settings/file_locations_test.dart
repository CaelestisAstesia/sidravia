import 'dart:io';
import 'dart:ui' as ui;

import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/features/settings/file_locations_dialog.dart';
import 'package:sidravia_gui/platform/paths/file_locations.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';

import '../../support/capture_fonts.dart';

void main() {
  const output = String.fromEnvironment('LOCATION_CAPTURE');
  if (output.isNotEmpty) {
    setUpAll(() => loadCaptureFonts(forCapture: true));
  }
  for (final width in [360, 900]) {
    for (final dark in [true, false]) {
      testWidgets('Locations $width dark=$dark', (t) async {
        t.view.devicePixelRatio = 1;
        t.view.physicalSize = Size(width.toDouble(), 720);
        addTearDown(t.view.resetPhysicalSize);
        addTearDown(t.view.resetDevicePixelRatio);
        final key = GlobalKey();
        final items = Future.value(<FileLocation>[
          (
            key: 'configurations',
            path: r'C:\Windows\ServiceProfiles\Sidravia\AppData\Local\Sidravia\operators\S-1-5-21-123-456-789-1000\configurations.json',
            protected: true,
          ),
          (
            key: 'preferences',
            path: r'C:\Users\Demo\AppData\Roaming\Sidravia\preferences.json',
            protected: false,
          ),
          (
            key: 'logs',
            path: r'C:\Users\Demo\AppData\Local\Sidravia\logs',
            protected: false,
          ),
          (
            key: 'installation',
            path: r'C:\Program Files\Sidravia',
            protected: false,
          ),
        ]);
        final theme = dark ? AppTheme.dark() : AppTheme.light();
        await t.pumpWidget(
          RepaintBoundary(
            key: key,
            child: MaterialApp(
              debugShowCheckedModeBanner: false,
              theme: output.isEmpty
                  ? theme
                  : theme.copyWith(
                      textTheme: theme.textTheme.apply(fontFamily: 'Demo'),
                      dialogTheme: DialogThemeData(
                        titleTextStyle: TextStyle(
                          color: theme.colorScheme.onSurface,
                          fontFamily: 'Demo',
                          fontSize: 22,
                        ),
                        contentTextStyle: TextStyle(
                          color: theme.colorScheme.onSurface,
                          fontFamily: 'Demo',
                        ),
                      ),
                      textButtonTheme: TextButtonThemeData(
                        style: TextButton.styleFrom(
                          textStyle: const TextStyle(fontFamily: 'Demo'),
                        ),
                      ),
                    ),
              home: Scaffold(
                body: Builder(
                  builder: (context) => TextButton(
                    onPressed: () => showDialog<void>(
                      context: context,
                      builder: (_) => FileLocationsDialog(locations: items),
                    ),
                    child: const Text('Open'),
                  ),
                ),
              ),
            ),
          ),
        );
        await t.tap(find.text('Open'));
        await t.pumpAndSettle();
        expect(find.byTooltip('复制路径'), findsNWidgets(4));
        expect(find.byTooltip('打开所在目录'), findsNWidgets(3));
        expect(find.text('服务账户专用目录'), findsOneWidget);
        expect(t.takeException(), isNull);
        if (output.isNotEmpty) {
          final boundary =
              key.currentContext!.findRenderObject() as RenderRepaintBoundary;
          await t.runAsync(() async {
            final image = await boundary.toImage();
            final data = await image.toByteData(format: ui.ImageByteFormat.png);
            await File('$output/paths-$width-$dark.png')
                .writeAsBytes(data!.buffer.asUint8List());
            image.dispose();
          });
        }
        await t.tap(find.text('关闭'));
        await t.pumpAndSettle();
        expect(find.text('文件位置'), findsNothing);
      });
    }
  }
}
