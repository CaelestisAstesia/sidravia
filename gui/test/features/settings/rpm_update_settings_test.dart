import '../../support/pump_pending.dart';

import 'dart:async';
import 'dart:io';
import 'dart:ui' as ui;

import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/dev/offline_demo_client.dart';
import 'package:sidravia_gui/features/settings/settings_page.dart';
import 'package:sidravia_gui/features/settings/update_settings.dart';
import 'package:sidravia_gui/platform/installation/data_cleanup.dart';
import 'package:sidravia_gui/platform/integration_failure.dart';
import 'package:sidravia_gui/platform/update/package_update_checker.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:sidravia_gui/shared/widgets/design_widgets.dart';

import '../../support/capture_fonts.dart' as fonts;
import '../../support/installation_manager_fixture.dart' show FakeManager;

const _capture = String.fromEnvironment('GEN_FRONTEND_OUTPUT');

class _UpdateManager extends FakeManager
    implements PackageUpdateChecker, DataCleanupManager {
  final cleanupPreview = Completer<DataCleanupPreview?>();

  @override
  Future<DataCleanupPreview?> previewCleanup() => cleanupPreview.future;

  @override
  Future<void> applyCleanup(String confirmation) async =>
      throw StateError('cleanup should not run from the update setting');

  @override
  bool supportsUpdateCheck = false;
  @override
  bool usesSystemPackageManager = true;
  var pendingCheck = Completer<PackageUpdate>();
  String? openedVersion;
  int checks = 0;

  @override
  Future<PackageUpdate> checkUpdate() {
    checks++;
    return pendingCheck.future;
  }

  @override
  Future<void> installUpdate(String candidateId) async =>
      throw StateError('system package must not install through the updater');

  @override
  Future<void> openReleasePage(String version) async {
    openedVersion = version;
  }
}

void main() {
  testWidgets('portable update check omits the package-manager hint', (
    tester,
  ) async {
    final manager = _UpdateManager()..usesSystemPackageManager = false;
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(body: UpdateSettings(checker: manager)),
      ),
    );
    expect(find.text('检查更新'), findsOneWidget);
    expect(find.text('通过系统包管理器安装更新'), findsNothing);
  });

  for (final width in [360.0, 960.0]) {
    for (final dark in [false, true]) {
      testWidgets('RPM update check in settings at $width dark=$dark', (
        tester,
      ) async {
        await tester.binding.setSurfaceSize(Size(width, 760));
        addTearDown(() => tester.binding.setSurfaceSize(null));
        if (_capture.isNotEmpty) {
          await tester.runAsync(() => fonts.loadCaptureFonts(forCapture: true));
        }
        final manager = _UpdateManager();
        final controller = GuiController(
          bootstrapper: OfflineDemoBootstrap(),
          connector: (_) async => OfflineDemoClient(),
        );
        addTearDown(controller.dispose);
        final captureKey = GlobalKey();
        Widget page() => MaterialApp(
          theme: dark ? AppTheme.dark() : AppTheme.light(),
          home: RepaintBoundary(
            key: captureKey,
            child: Scaffold(
              body: SettingsPage(
                controller: controller,
                onNavigate: (_) {},
                onBack: () {},
                createIntegrationManager: () => manager,
              ),
            ),
          ),
        );
        await tester.pumpWidget(page());
        await tester.pumpAndSettle();
        expect(find.text('软件更新'), findsNothing);

        manager.supportsUpdateCheck = true;
        await tester.pumpWidget(page());
        await tester.pumpAndSettle();
        final check = find.widgetWithText(OutlinedButton, '检查更新');
        expect(find.text('通过系统包管理器安装更新'), findsOneWidget);
        final updateRow = find.widgetWithText(DesignRow, '软件更新');
        final versionRow = find.widgetWithText(DesignRow, '软件版本');
        void expectSingleDivider() {
          expect(find.text('清理本机数据'), findsNothing);
          final boundary = tester.getBottomLeft(updateRow).dy;
          expect(tester.getTopLeft(versionRow).dy, boundary);
          final separators = tester
              .renderObjectList<RenderBox>(find.byType(DesignDivider))
              .where(
                (box) =>
                    (box.localToGlobal(Offset.zero).dy - boundary).abs() < .01,
              );
          expect(separators, hasLength(1));
        }

        expectSingleDivider();
        if (dark) {
          manager.cleanupPreview.completeError(
            const IntegrationFailure('无法预览此安装的清理范围。'),
          );
        } else {
          manager.cleanupPreview.complete(null);
        }
        await tester.pumpAndSettle();
        expectSingleDivider();
        await tester.ensureVisible(check);
        await tester.pump();
        await tester.tap(check);
        await pumpPending(tester);
        expect(find.byType(CircularProgressIndicator), findsOneWidget);
        expect(find.text('正在检查…'), findsOneWidget);
        expect(tester.widget<OutlinedButton>(check).onPressed, isNull);
        expect(manager.checks, 1);
        manager.pendingCheck.complete(
          const PackageUpdate(
            state: UpdateCheckState.available,
            version: '0.6.0-alpha.1',
            notes: '校验 RPM 更新',
            installCandidateId: '2:22',
          ),
        );
        await tester.pumpAndSettle();
        expect(find.text('0.6.0-alpha.1'), findsOneWidget);
        expect(find.text('校验 RPM 更新'), findsOneWidget);
        expect(find.text('下载并安装更新'), findsNothing);
        final release = find.text('查看发布与下载页面');
        await tester.ensureVisible(release);
        await tester.pump();
        await tester.tap(release);
        await tester.pumpAndSettle();
        expect(manager.openedVersion, '0.6.0-alpha.1');
        expect(tester.takeException(), isNull);

        if (_capture.isNotEmpty) {
          await tester.runAsync(() async {
            final boundary =
                captureKey.currentContext!.findRenderObject()
                    as RenderRepaintBoundary;
            final image = await boundary.toImage();
            try {
              final data = (await image.toByteData(
                format: ui.ImageByteFormat.png,
              ))!;
              await Directory(_capture).create(recursive: true);
              await File(
                '$_capture/rpm-update-${width.toInt()}-${dark ? 'dark' : 'light'}.png',
              ).writeAsBytes(data.buffer.asUint8List());
            } finally {
              image.dispose();
            }
          });
        }

        manager.pendingCheck = Completer<PackageUpdate>();
        await tester.ensureVisible(check);
        await tester.pump();
        await tester.tap(check);
        await tester.pump();
        manager.pendingCheck.completeError(
          const IntegrationFailure('更新来源暂时不可用。'),
        );
        await tester.pumpAndSettle();
        expect(find.text('更新来源暂时不可用'), findsOneWidget);
        expect(release, findsNothing);

        for (final entry in {
          UpdateCheckState.upToDate: '当前已是最新版本',
          UpdateCheckState.aheadOfChannel: '当前版本高于此通道已发布的版本',
          UpdateCheckState.noCompatibleRelease: '未找到适用于当前安装的更新包',
        }.entries) {
          manager.pendingCheck = Completer<PackageUpdate>();
          await tester.ensureVisible(check);
          await tester.pump();
          await tester.tap(check);
          manager.pendingCheck.complete(PackageUpdate(state: entry.key));
          await tester.pumpAndSettle();
          expect(find.text(entry.value), findsOneWidget);
          expect(release, findsNothing);
        }
        await tester.pumpWidget(const SizedBox());
        await tester.pumpAndSettle();
        expect(manager.closed, isTrue);
      }, variant: TargetPlatformVariant({TargetPlatform.linux}));
    }
  }
}
