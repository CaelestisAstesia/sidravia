import 'package:sidravia_gui/preferences/gui_settings.dart';
import 'package:sidravia_gui/preferences/gui_preferences.dart';
import 'package:sidravia_gui/shared/widgets/design_controls.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';

import 'dart:async';

import '../support/announcement_shell_fixture.dart' as school_dispatch;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/app/sidravia_app.dart';
import 'package:sidravia_gui/app/navigation/app_destination.dart';
import 'package:sidravia_gui/bootstrap/gui_bootstrap.dart';
import 'package:sidravia_gui/desktop/desktop_presence.dart';
import 'package:sidravia_gui/desktop/tray_popover_contract.dart';
import 'package:sidravia_gui/dev/offline_demo_client.dart';
import 'package:sidravia_gui/features/diagnostics/connection_diagnostics_page.dart';
import 'package:sidravia_gui/features/configuration/configuration_page.dart';
import 'package:sidravia_gui/features/configuration/configuration_catalog_page.dart';
import 'package:sidravia_gui/features/home/home_page.dart';
import 'package:sidravia_gui/features/settings/settings_page.dart';
import 'package:sidravia_gui/app/sidravia_shell.dart';

import '../support/offline_gui_controller.dart';

void main() {
  testWidgets('desktop motion follows preferences and system across sizes', (
    tester,
  ) async {
    final client = OfflineCatalogDemoClient();
    final controller = offlineGuiController(client);
    final prefs = GuiPreferences();
    await controller.start();
    addTearDown(() => tester.binding.setSurfaceSize(null));
    await tester.binding.setSurfaceSize(const Size(1440, 1000));
    Future<void> render(bool system) async {
      await tester.pumpWidget(
        GuiPreferencesScope(
          appearance: prefs,
          child: MaterialApp(
            theme: AppTheme.dark(),
            home: MediaQuery(
              data: MediaQueryData(
                size: const Size(1440, 1000),
                disableAnimations: system,
              ),
              child: SidraviaShell(controller: controller),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
    }

    await render(false);
    await tester.tap(find.byTooltip('设置'));
    await tester.pump();
    final transition = find
        .ancestor(of: find.byType(SettingsPage), matching: find.byType(Opacity))
        .first;
    expect(tester.widget<Opacity>(transition).opacity, lessThan(1));
    await tester.pumpAndSettle();
    expect(tester.widget<Opacity>(transition).opacity, 1);
    final picker = find.byKey(const ValueKey("palette-selector"));
    await tester.ensureVisible(picker);
    await tester.tap(picker);
    await tester.pumpAndSettle();
    await tester.tap(find.text("鸢尾紫"));
    await tester.pumpAndSettle();
    expect(prefs.palette, GuiPalette.iris);
    final toggle = find.byWidgetPredicate(
      (widget) => widget is DesignSwitch && widget.label == '减少动效',
    );
    await tester.ensureVisible(toggle);
    await tester.tap(toggle);
    await tester.pumpAndSettle();
    expect(prefs.reduceMotion, isTrue);
    await tester.tap(find.byTooltip('仪表盘'));
    await tester.pump();
    expect(
      tester
          .widget<Opacity>(
            find
                .ancestor(
                  of: find.byType(HomePage),
                  matching: find.byType(Opacity),
                )
                .first,
          )
          .opacity,
      1,
    );
    prefs.reduceMotion = false;
    await render(true);
    await tester.tap(find.byTooltip('设置'));
    await tester.pumpAndSettle();
    expect(tester.widget<DesignSwitch>(toggle).onChanged, isNull);
    expect(tester.widget<DesignSwitch>(toggle).value, isTrue);
    expect(prefs.reduceMotion, isFalse);
    await tester.pumpWidget(const SizedBox.shrink());
    await prefs.settled;
    prefs.dispose();
    controller.dispose();
    client.dispose();
  }, variant: TargetPlatformVariant({TargetPlatform.linux}));
  testWidgets(
    'desktop sidebar preserves drafts and separates editing from selection',
    (tester) async {
      addTearDown(() => tester.binding.setSurfaceSize(null));
      await tester.binding.setSurfaceSize(const Size(960, 800));
      final client = OfflineCatalogDemoClient()
        ..selectScenario('multiple_configurations');
      final controller = offlineGuiController(client);
      await controller.start();
      await tester.pumpWidget(
        MaterialApp(
          theme: AppTheme.dark().copyWith(platform: TargetPlatform.windows),
          home: SidraviaShell(controller: controller),
        ),
      );
      await tester.pumpAndSettle();
      Future<void> tap(Finder f) async {
        await tester.tap(f);
        await tester.pumpAndSettle();
      }

      Rect rect(String key) => tester.getRect(find.byKey(ValueKey(key)));
      final status = rect('home-status');
      expect(rect('home-actions').center.dy, status.center.dy);
      expect(rect('home-header').center.dy, status.center.dy);
      await tap(find.byTooltip('配置'));
      expect(rect('configuration-demo-config').left, status.left + 7);
      await tap(find.byKey(const ValueKey('configuration-demo-lab')));
      expect(controller.capabilities.selectedConfiguration?.id, 'demo-config');
      expect(find.text('选择配置'), findsOneWidget);
      await tester.enterText(find.byType(TextField).first, 'draft-user');
      await tester.pumpAndSettle();
      await tap(find.byTooltip('设置'));
      await tap(find.text('继续编辑'));
      for (final width in [680.0, 760.0, 960.0]) {
        await tester.binding.setSurfaceSize(Size(width, 800));
        await tester.pumpAndSettle();
        expect(find.text('draft-user'), findsOneWidget);
      }
      await tap(find.byKey(const ValueKey('configuration-demo-config')));
      await tap(find.text('放弃修改'));
      expect(find.text('draft-user'), findsNothing);
      await tap(find.byKey(const ValueKey('configuration-demo-lab')));
      await tap(find.text('选择配置'));
      expect(controller.capabilities.selectedConfiguration?.id, 'demo-lab');
      await tap(find.byTooltip('设置'));
      final appearance = rect('appearance-selector');
      final log = rect('log-level-selector');
      expect(appearance.size, log.size);
      expect(log.right, status.right - 16);
      expect(rect('announcement-frequency-selector').right, appearance.right);
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
      client.dispose();
    },
  );
  testWidgets('HTML MVP uses a single surface without the legacy sidebar', (
    tester,
  ) async {
    final controller = GuiController(
      bootstrapper: const UnsupportedGuiBootstrapper(),
      connector: (_) => fail('unexpected IPC connection'),
    );
    try {
      await tester.pumpWidget(
        MaterialApp(home: SidraviaShell(controller: controller)),
      );
      expect(find.text('正在连接服务'), findsOneWidget);
      expect(find.text('尚未配置'), findsNothing);
      expect(find.byTooltip('设置'), findsOneWidget);
      expect(find.byKey(const ValueKey<String>('wide-sidebar')), findsNothing);
    } finally {
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
    }
  });

  testWidgets('tray navigation uses the existing destination stack', (
    tester,
  ) async {
    final controller = GuiController(
      bootstrapper: const UnsupportedGuiBootstrapper(),
      connector: (_) => fail('unexpected IPC connection'),
    );
    final shellKey = GlobalKey<SidraviaShellState>();
    try {
      await tester.pumpWidget(
        MaterialApp(
          home: SidraviaShell(key: shellKey, controller: controller),
        ),
      );
      expect(
        await shellKey.currentState!.navigateFromTray(AppPage.settings),
        isTrue,
      );
      await tester.pumpAndSettle();
      expect(find.byType(SettingsPage), findsOneWidget);
      expect(find.byTooltip('返回'), findsOneWidget);
      expect(
        await shellKey.currentState!.navigateFromTray(AppPage.home),
        isTrue,
      );
      await tester.pumpAndSettle();
      expect(find.byType(HomePage), findsOneWidget);
      await shellKey.currentState!.navigateFromTray(AppPage.diagnostics);
      await tester.pumpAndSettle();
      await shellKey.currentState!.navigateFromTray(AppPage.settings);
      await tester.pumpAndSettle();
      expect(find.byTooltip('返回'), findsOneWidget);
      expect(find.text('返回仪表盘'), findsNothing);
      await tester.tap(find.byTooltip('返回'));
      await tester.pumpAndSettle();
      expect(find.byType(ConnectionDiagnosticsPage), findsOneWidget);
    } finally {
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
    }
  });

  testWidgets('stale desktop navigation preserves a draft after confirmation', (
    tester,
  ) async {
    final client = OfflineDemoClient();
    final controller = offlineGuiController(client);
    final key = GlobalKey<SidraviaShellState>();
    try {
      await controller.start();
      await tester.pumpWidget(
        MaterialApp(
          home: SidraviaShell(key: key, controller: controller),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('home-configuration-button')));
      await tester.pumpAndSettle();
      final username = find.byType(TextField).first;
      await tester.enterText(username, 'local-draft');
      final draft = tester.widget<TextField>(username).controller!;
      var current = true;
      final navigation = key.currentState!.navigateFromTray(
        AppPage.diagnostics,
        isCurrent: () => current,
      );
      await tester.pumpAndSettle();
      expect(find.text('放弃未保存的修改？'), findsOneWidget);
      current = false;
      await tester.tap(find.text('放弃修改'));
      await tester.pumpAndSettle();
      expect(await navigation, isFalse);
      expect(find.byType(ConfigurationPage), findsOneWidget);
      expect(draft.text, 'local-draft');
    } finally {
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
      client.dispose();
    }
  });

  testWidgets('shell forwards log opener to diagnostics', (tester) async {
    final controller = GuiController(
      bootstrapper: const UnsupportedGuiBootstrapper(),
      connector: (_) => fail('unexpected IPC connection'),
    );
    final key = GlobalKey<SidraviaShellState>();
    var calls = 0;
    try {
      await tester.pumpWidget(
        MaterialApp(
          home: SidraviaShell(
            key: key,
            controller: controller,
            onOpenLogDirectory: () async {
              calls++;
              return true;
            },
          ),
        ),
      );
      await key.currentState!.navigateFromTray(AppPage.diagnostics);
      await tester.pumpAndSettle();
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.text('打开日志目录'));
      await tester.pump();
      await tester.tap(find.text('打开日志目录'));
      await tester.pumpAndSettle();
      expect(calls, 1);
    } finally {
      await tester.pumpWidget(const SizedBox.shrink());
      await controller.close();
      controller.dispose();
    }
  });

  testWidgets('tray create is revalidated after restoring the main window', (
    tester,
  ) async {
    final restore = Completer<void>();
    const channel = MethodChannel(desktopPresenceChannelName);
    Future<Object?> nativeCallHandler(MethodCall call) async {
      if (call.method == 'initialize') return 'primary';
      if (call.method == 'getVisibility') return true;
      if (call.method == 'restoreMain') {
        await restore.future;
      }
      return null;
    }

    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, nativeCallHandler);
    final client = OfflineDemoClient()..selectScenario('empty');
    final controller = offlineGuiController(client);
    final desktop = DesktopPresence();
    await desktop.initialize();
    try {
      await tester.pumpWidget(
        SidraviaApp(controller: controller, desktopPresence: desktop),
      );
      await tester.pumpAndSettle();
      expect(find.text('尚未配置'), findsAtLeastNWidgets(1));
      expect(
        Localizations.localeOf(tester.element(find.byType(HomePage))),
        const Locale.fromSubtags(
          languageCode: 'zh',
          scriptCode: 'Hans',
          countryCode: 'CN',
        ),
      );

      final pending = desktop.onTrayAction!(
        const TrayIntent(TrayIntentKind.addConfiguration),
      );
      await tester.pump();
      expect(
        await controller.createConfiguration(
          institutionProfileId: 'jlu-521d',
          username: 'demo',
          password: 'secret',
        ),
        isTrue,
      );
      restore.complete();
      await pending;
      await tester.pumpAndSettle();
      expect(find.byType(ConfigurationPage), findsNothing);
      expect(find.byType(HomePage), findsOneWidget);
    } finally {
      if (!restore.isCompleted) restore.complete();
      await tester.pumpWidget(const SizedBox.shrink());
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(channel, null);
      client.dispose();
    }
  });

  for (final size in const [
    Size(360, 640),
    Size(400, 690),
    Size(900, 720),
    Size(1440, 900),
  ]) {
    testWidgets('page navigation and home announcements at $size', (
      tester,
    ) async {
      final client = OfflineDemoClient(now: DateTime.utc(2026, 10, 10));
      final controller = offlineGuiController(client);
      await controller.start();
      final announcements = await school_dispatch.manualAnnouncements(
        tester,
        controller,
      );
      try {
        await announcements.start();
        await tester.binding.setSurfaceSize(size);
        await tester.pumpWidget(
          MaterialApp(
            theme: ThemeData(platform: TargetPlatform.windows),
            home: SidraviaShell(
              controller: controller,
              announcements: announcements,
            ),
          ),
        );
        await tester.pumpAndSettle();

        Future<void> tapVisible(Finder target) async {
          await tester.ensureVisible(target);
          await tester.pump();
          await tester.tap(target);
          await tester.pumpAndSettle();
          expect(tester.takeException(), isNull);
          expect(find.byKey(const ValueKey('desktop-header')), findsNothing);
          expect(
            find.byKey(const ValueKey('desktop-announcement-entry')),
            findsNothing,
          );
        }

        expect(find.byType(HomePage), findsOneWidget);
        expect(tester.takeException(), isNull);
        await tapVisible(find.byKey(const ValueKey('home-notice')));
        expect(find.text('当前环境暂不支持应用内公告'), findsOneWidget);
        expect(find.byType(Dialog), findsNothing);

        await tapVisible(
          find.byKey(const ValueKey('home-configuration-button')),
        );
        expect(find.byType(ConfigurationPage), findsOneWidget);
        final wide = size.width >= 760;
        await tapVisible(find.byTooltip(wide ? '仪表盘' : '返回'));
        expect(find.byType(HomePage), findsOneWidget);

        await tapVisible(find.byTooltip('设置'));
        expect(find.byType(SettingsPage), findsOneWidget);
        if (wide) {
          await tapVisible(find.byTooltip('配置'));
          expect(find.byType(ConfigurationPage), findsOneWidget);
          await tapVisible(find.byTooltip('设置'));
        } else {
          await tapVisible(find.text('连接配置'));
          expect(find.byType(ConfigurationCatalogPage), findsOneWidget);
          await tapVisible(find.byTooltip('返回'));
          expect(find.byType(SettingsPage), findsOneWidget);
        }
        await tapVisible(find.text('连接与诊断'));
        expect(find.byType(ConnectionDiagnosticsPage), findsOneWidget);
        expect(find.byType(ConnectionDiagnosticsPage), findsOneWidget);
        await tapVisible(find.byTooltip('返回'));
        expect(find.byType(SettingsPage), findsOneWidget);
        await tapVisible(find.byTooltip(wide ? '仪表盘' : '返回'));
        expect(find.byType(HomePage), findsOneWidget);

        await tapVisible(find.byTooltip('设置'));
        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await tester.pumpAndSettle();
        expect(find.byType(HomePage), findsOneWidget);
        await tapVisible(find.byTooltip('设置'));
        await tester.sendKeyDownEvent(LogicalKeyboardKey.altLeft);
        await tester.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
        await tester.sendKeyUpEvent(LogicalKeyboardKey.altLeft);
        await tester.pumpAndSettle();
        expect(find.byType(HomePage), findsOneWidget);
        expect(tester.takeException(), isNull);
      } finally {
        await tester.pump();
        await school_dispatch.pumpCleanup(tester, () async {
          await announcements.close();
          await controller.close();
        });
        await tester.pumpWidget(const SizedBox.shrink());
        controller.dispose();
        announcements.dispose();
        client.dispose();
        await tester.binding.setSurfaceSize(null);
      }
      expect(client.closed, isTrue);
    });
  }
}
