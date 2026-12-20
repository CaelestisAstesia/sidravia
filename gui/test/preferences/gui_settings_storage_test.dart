import 'dart:io';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:sidravia_gui/app/sidravia_app.dart';
import 'package:sidravia_gui/connection/gui_controller.dart';
import 'package:sidravia_gui/dev/offline_demo_client.dart';
import 'package:sidravia_gui/features/home/home_page.dart';
import 'package:sidravia_gui/preferences/gui_preferences.dart';

import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/platform/settings/gui_settings_storage_io.dart';
import 'package:sidravia_gui/preferences/gui_settings.dart';

import '../support/offline_gui_controller.dart';

void main() {
  late Directory root;
  setUp(() {
    root = Directory.systemTemp.createTempSync('sidravia-gui-settings-');
  });
  tearDown(() => root.deleteSync(recursive: true));

  test(
    'cleanup enables saving after a failed first read and survives reopen',
    () async {
      final file = File('${root.path}/preferences.json');
      await file.writeAsString('broken');
      GuiPreferences open() => GuiPreferences(
        store: FileGuiSettingsStore(file.path, coordinateCleanup: true),
      );
      final prefs = open();
      addTearDown(prefs.dispose);
      await prefs.initialize();
      expect(prefs.feedback, isNotNull);
      prefs.value = ThemeMode.light;
      await prefs.clearPersistedData(() async {
        expect(await file.readAsString(), 'broken');
        await file.delete();
      });
      expect(prefs.feedback, isNull);
      expect(prefs.value, ThemeMode.system);
      prefs.value = ThemeMode.dark;
      await prefs.settled;
      final reopened = open();
      addTearDown(reopened.dispose);
      await reopened.initialize();
      expect(reopened.value, ThemeMode.dark);
    },
  );

  for (final failure in ['cleanup', 'read', 'recreated']) {
    test('cleanup protects preferences on $failure', () async {
      final file = File('${root.path}/preferences.json');
      await file.writeAsString('broken');
      final prefs = GuiPreferences(
        store: FileGuiSettingsStore(file.path, coordinateCleanup: true),
      );
      addTearDown(prefs.dispose);
      await prefs.initialize();
      if (failure == 'cleanup') {
        await expectLater(
          prefs.clearPersistedData(() async => throw StateError('failed')),
          throwsStateError,
        );
      } else {
        await prefs.clearPersistedData(() async {
          if (failure == 'recreated') {
            await file.writeAsString(
              encodeGuiSettings(const GuiSettings(reduceMotion: true)),
            );
          }
        });
      }
      final before = await file.readAsString();
      prefs.value = ThemeMode.dark;
      await prefs.settled;
      expect(prefs.feedback, contains('不会写入'));
      expect(await file.readAsString(), before);
      await prefs.clearPersistedData(() async {
        await file.delete();
      });
      expect(prefs.feedback, isNull);
    });
  }

  for (final separator in {'/', Platform.pathSeparator}) {
    test(
      'read legacy preferences, keep the original and prefer the new file ($separator)',
      () async {
        final previous = File('${root.path}/gui-settings.json');
        final current = File('${root.path}${separator}preferences.json');
        final raw = encodeGuiSettings(const GuiSettings(reduceMotion: true));
        await previous.writeAsString(raw);
        final store = FileGuiSettingsStore(
          current.path,
          coordinateCleanup: true,
        );
        expect((await store.read())!.reduceMotion, isTrue);
        expect(current.existsSync(), isFalse);
        await store.save(const GuiSettings(reduceMotion: false));
        expect(await previous.readAsString(), raw);
        expect((await store.read())!.reduceMotion, isFalse);
        await current.writeAsString('{');
        await expectLater(store.read(), throwsFormatException);
        await expectLater(store.save(const GuiSettings()), throwsStateError);
      },
    );
  }
  test('refuse a changed legacy source before first save', () async {
    final previous = File('${root.path}/gui-settings.json');
    final current = File('${root.path}/preferences.json');
    await previous.writeAsString(encodeGuiSettings(const GuiSettings()));
    final store = FileGuiSettingsStore(current.path);
    await store.read();
    await previous.writeAsString(
      encodeGuiSettings(const GuiSettings(reduceMotion: true)),
    );
    await expectLater(store.save(const GuiSettings()), throwsStateError);
    expect(current.existsSync(), isFalse);
  });
  test('motion settings reopen without a legacy migration backup', () async {
    final file = File('${root.path}/preferences.json');
    await file.writeAsString(
      encodeGuiSettings(
        const GuiSettings(reduceMotion: true, startBackend: false),
      ),
    );
    final store = FileGuiSettingsStore(
      file.path,
      replace: (temporary, destination) async {
        expect(
          root.listSync().where(
            (entry) => entry.path.contains('.preferences.backup-'),
          ),
          isEmpty,
        );
        await temporary.rename(destination);
      },
    );
    final prefs = GuiPreferences(store: store);
    await prefs.initialize();
    expect(prefs.reduceMotion, isTrue);
    expect(prefs.startBackend, isFalse);
    prefs.reduceMotion = false;
    await prefs.settled;
    expect(prefs.feedback, isNull);
    expect(jsonDecode(await file.readAsString())['schemaVersion'], 7);
    prefs.dispose();
  });

  test(
    'cleanup generation invalidates a viewer whose settings were absent',
    () async {
      final file = File('${root.path}/preferences.json');
      final store = FileGuiSettingsStore(file.path, coordinateCleanup: true);
      expect(await store.read(), isNull);
      await File('${file.path}.lock')
          .writeAsString('0123456789abcdef0123456789abcdef');
      await expectLater(store.save(const GuiSettings()), throwsStateError);
      expect(await file.exists(), isFalse);
    },
  );

  test(
    'stored preferences cannot be resurrected after external cleanup',
    () async {
      final file = File('${root.path}/preferences.json');
      const original = GuiSettings(appearanceMode: GuiAppearanceMode.dark);
      final store = FileGuiSettingsStore(file.path, coordinateCleanup: true);
      expect(await store.read(), isNull);
      await store.save(original);
      await file.delete();

      await expectLater(store.save(original), throwsStateError);
      expect(await file.exists(), isFalse);

      expect(await store.read(), isNull);
      await store.save(const GuiSettings());
      expect(await file.exists(), isTrue);
    },
  );

  test(
    'Windows migration backup keeps stricter original access rules',
    () async {
      final source = File('${root.path}/preferences.json');
      const old = '{"schemaVersion":1,"appearanceMode":"dark"}';
      await source.writeAsString(old);
      final script = File('${root.path}/permissions.ps1');
      await script.writeAsString(r'''
param([string]$Target,[string]$Mode)
$ErrorActionPreference = 'Stop'
$userSid = [Security.Principal.WindowsIdentity]::GetCurrent().User
if ($Mode -eq 'set') {
  $acl = New-Object Security.AccessControl.FileSecurity
  $acl.SetOwner($userSid)
  $acl.SetAccessRuleProtection($true,$false)
  $acl.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule($userSid,'FullControl','Allow')))
  $acl.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule((New-Object Security.Principal.SecurityIdentifier('S-1-5-18')),'FullControl','Allow')))
  [IO.File]::SetAccessControl($Target,$acl)
} elseif ($Mode -eq 'block' -or $Mode -eq 'unblock') {
  $acl = [IO.Directory]::GetAccessControl($Target)
  $rule = New-Object Security.AccessControl.FileSystemAccessRule($userSid,'CreateFiles','Deny')
  if ($Mode -eq 'block') { $acl.AddAccessRule($rule) } else { $acl.RemoveAccessRuleSpecific($rule) }
  [IO.Directory]::SetAccessControl($Target,$acl)
} else {
  $acl = [IO.File]::GetAccessControl($Target)
  if (-not $acl.AreAccessRulesProtected) { throw 'backup inheritance enabled' }
  $rules = @($acl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier]))
  if ($rules.Count -ne 2) { throw 'unexpected backup readers' }
  foreach ($rule in $rules) {
    if ($rule.IdentityReference.Value -ne $userSid.Value -and $rule.IdentityReference.Value -ne 'S-1-5-18') { throw 'unexpected backup reader' }
    if ($rule.AccessControlType -ne 'Allow' -or $rule.FileSystemRights -ne 'FullControl') { throw 'backup rights changed' }
  }
}
''');
      Future<void> permissions(String target, String mode) async {
        final result = await Process.run('powershell.exe', [
          '-NoProfile',
          '-NonInteractive',
          '-File',
          script.path,
          target,
          mode,
        ]);
        expect(result.exitCode, 0, reason: '${result.stdout}${result.stderr}');
      }

      await permissions(source.path, 'set');
      final store = FileGuiSettingsStore(
        source.path,
        replace: (temporary, destination) async {
          final backup = root.listSync().whereType<File>().singleWhere(
            (file) => file.path.contains('.preferences.backup-'),
          );
          expect(await backup.readAsString(), old);
          await permissions(backup.path, 'check');
          await temporary.rename(destination);
        },
      );
      await store.read();
      await store.save(
        const GuiSettings(appearanceMode: GuiAppearanceMode.light),
      );
      expect(
        root.listSync().where(
          (file) => file.path.contains('.preferences.backup-'),
        ),
        isEmpty,
      );
      final denied = Directory('${root.path}/denied')..createSync();
      final deniedSource = File('${denied.path}/preferences.json');
      await deniedSource.writeAsString(old);
      final deniedStore = FileGuiSettingsStore(deniedSource.path);
      await deniedStore.read();
      await permissions(denied.path, 'block');
      try {
        await expectLater(
          deniedStore.save(const GuiSettings()),
          throwsA(isA<FileSystemException>()),
        );
        expect(await deniedSource.readAsString(), old);
      } finally {
        await permissions(denied.path, 'unblock');
      }
    },
    skip: !Platform.isWindows,
  );

  test(
    'successful migration retry deletes its own copy and preserves history',
    () async {
      final path = '${root.path}/preferences.json';
      final historical = File(
        '${root.path}/.preferences.backup-historical.json',
      );
      const original = ' {"schemaVersion":1,"appearanceMode":"dark"}\n';
      await File(path).writeAsString(original);
      await historical.writeAsString('historical');
      var fail = true;
      final store = FileGuiSettingsStore(
        path,
        replace: (temporary, destination) async {
          if (fail) throw const FileSystemException('synthetic commit failure');
          await temporary.rename(destination);
        },
      );
      final settings = (await store.read())!;
      expect(settings.appearanceMode, GuiAppearanceMode.dark);
      Iterable<File> backups() => root.listSync().whereType<File>().where(
        (entry) => entry.path.contains('.preferences.backup-'),
      );
      expect(backups().length, 1, reason: 'read must not write a backup');

      await expectLater(
        store.save(settings),
        throwsA(isA<FileSystemException>()),
      );
      expect(await File(path).readAsString(), original);
      expect(backups().length, 2);
      // The directory listing can use different path separators on Windows.
      final retained = backups().singleWhere(
        (file) => !FileSystemEntity.identicalSync(file.path, historical.path),
      );
      expect(await retained.readAsString(), original);

      fail = false;
      await store.save(settings);
      expect(
        FileSystemEntity.identicalSync(backups().single.path, historical.path),
        isTrue,
      );
      expect(await historical.readAsString(), 'historical');
      expect((await store.read())?.appearanceMode, GuiAppearanceMode.dark);
      expect(jsonDecode(await File(path).readAsString())['schemaVersion'], 6);
    },
  );

  test('a changed migration backup survives the completed save', () async {
    final path = '${root.path}/preferences.json';
    const original = '{"schemaVersion":1,"appearanceMode":"dark"}';
    await File(path).writeAsString(original);
    final store = FileGuiSettingsStore(
      path,
      replace: (temporary, destination) async {
        final backup = root.listSync().whereType<File>().singleWhere(
          (file) => file.path.contains('.preferences.backup-'),
        );
        await backup.writeAsString('external');
        await temporary.rename(destination);
      },
    );
    final settings = (await store.read())!;
    await store.save(settings);
    final retained = root.listSync().whereType<File>().singleWhere(
      (file) => file.path.contains('.preferences.backup-'),
    );
    expect(await retained.readAsString(), 'external');
    expect((await store.read())?.appearanceMode, GuiAppearanceMode.dark);
  });

  test('invalid replacement bytes leave the migration backup intact', () async {
    final path = '${root.path}/preferences.json';
    const original = '{"schemaVersion":1,"appearanceMode":"dark"}';
    await File(path).writeAsString(original);
    final store = FileGuiSettingsStore(
      path,
      replace: (temporary, destination) async {
        await temporary.rename(destination);
        await File(destination).writeAsBytes([255]);
      },
    );
    final settings = (await store.read())!;
    await store.save(settings);
    final retained = root.listSync().whereType<File>().singleWhere(
      (file) => file.path.contains('.preferences.backup-'),
    );
    expect(await retained.readAsString(), original);
  });

  test(
    'external old preference changes abort migration without overwriting',
    () async {
      final path = '${root.path}/preferences.json';
      await File(path)
          .writeAsString('{"schemaVersion":1,"appearanceMode":"dark"}');
      final store = FileGuiSettingsStore(path);
      final settings = await store.read();
      const external = '{"schemaVersion":1,"appearanceMode":"light"}';
      await File(path).writeAsString(external);
      await expectLater(store.save(settings!), throwsStateError);
      expect(await File(path).readAsString(), external);
      expect(root.listSync().length, 1);
    },
  );

  testWidgets(
    'new formal application restores disk theme; system still follows brightness',
    (tester) async {
      final path = '${root.path}/preferences.json';
      for (final mode in [ThemeMode.dark, ThemeMode.system]) {
        final first = (await tester.runAsync(() async {
          final owner = GuiPreferences(store: FileGuiSettingsStore(path));
          await owner.initialize();
          owner.value = mode;
          await owner.settled;
          return owner;
        }))!;
        final client = OfflineDemoClient();
        final controller = offlineGuiController(client);
        await tester.pumpWidget(
          SidraviaApp(controller: controller, appearance: first),
        );
        await tester.pumpAndSettle();
        await tester.pumpWidget(const SizedBox.shrink());
        client.dispose();
        final second = (await tester.runAsync(() async {
          final owner = GuiPreferences(store: FileGuiSettingsStore(path));
          await owner.initialize();
          return owner;
        }))!;
        expect(second.value, mode);
        final client2 = OfflineDemoClient();
        final controller2 = GuiController(
          bootstrapper: OfflineDemoBootstrap(),
          connector: (_) async => client2,
        );
        tester.platformDispatcher.platformBrightnessTestValue =
            Brightness.light;
        await tester.pumpWidget(
          SidraviaApp(controller: controller2, appearance: second),
        );
        await tester.pumpAndSettle();
        if (mode == ThemeMode.system) {
          expect(
            Theme.of(tester.element(find.byType(HomePage))).brightness,
            Brightness.light,
          );
          tester.platformDispatcher.platformBrightnessTestValue =
              Brightness.dark;
          await tester.pumpAndSettle();
          expect(
            Theme.of(tester.element(find.byType(HomePage))).brightness,
            Brightness.dark,
          );
          expect(
            (await tester.runAsync(() => FileGuiSettingsStore(path).read()))
                ?.appearanceMode,
            GuiAppearanceMode.system,
          );
        } else {
          expect(
            Theme.of(tester.element(find.byType(HomePage))).brightness,
            Brightness.dark,
          );
        }
        await tester.pumpWidget(const SizedBox.shrink());
        client2.dispose();
        tester.platformDispatcher.clearPlatformBrightnessTestValue();
      }
    },
  );
  test('installed portable namespace mirror Go layouts and ignore working directory', () {
    final exe = '${root.path}/program';
    Directory(exe).createSync();
    final user = '${root.path}/user';
    for (final portable in [false, true]) {
      final description = portable
          ? 'sidravia-layout-v1 portable gui\n'
          : 'sidravia-layout-v1 installed\n';
      for (final ns in ['', 'mock-test', 'a.b_c-9']) {
        final result = resolveWindowsGuiSettings(
          executable: '$exe/Sidravia.exe',
          userConfigRoot: user,
          namespace: ns,
          description: description,
        );
        final prefix = portable
            ? (ns.isEmpty ? '$exe/config' : '$exe/namespaces/$ns')
            : (ns.isEmpty ? '$user/Sidravia' : '$user/Sidravia/namespaces/$ns');
        expect(result.path, File('$prefix/preferences.json').uri.toFilePath());
        expect(result.mode, portable ? 'portable' : 'installed');
        final previous = Directory.current;
        try {
          Directory.current = root;
          expect(
            resolveWindowsGuiSettings(
              executable: '$exe/Sidravia.exe',
              userConfigRoot: user,
              namespace: ns,
              description: description,
            ).path,
            result.path,
          );
        } finally {
          Directory.current = previous;
        }
      }
    }
  });
  test('drive or filesystem root produces a clean joined path', () {
    final driveRoot = Platform.isWindows
        ? '${root.path.substring(0, 2)}${Platform.pathSeparator}'
        : '/';
    final result = resolveWindowsGuiSettings(
      executable: '${driveRoot}Sidravia.exe',
      userConfigRoot: driveRoot,
      description: 'sidravia-layout-v1 portable gui\n',
    );
    expect(
      result.path,
      '${driveRoot}config${Platform.pathSeparator}preferences.json',
    );
  });
  test('invalid namespace has no preference path', () {
    expect(
      () => resolveWindowsGuiSettings(
        executable: '${root.path}/Sidravia.exe',
        userConfigRoot: root.path,
        namespace: '../invalid',
        description: 'sidravia-layout-v1 portable gui\n',
      ),
      throwsFormatException,
    );
  });
  test('invalid layout descriptions never fall back to the user root', () {
    for (final description in [
      '',
      'sidravia-layout-v2 portable gui\n',
      'sidravia-layout-v1 portable gui',
      'sidravia-layout-v1 installed\r\n',
      'sidravia-layout-v1 installed\nextra\n',
    ]) {
      expect(
        () => resolveWindowsGuiSettings(
          executable: '${root.path}/Sidravia.exe',
          userConfigRoot: root.path,
          description: description,
        ),
        throwsFormatException,
      );
    }
  });
  test('preference reads precede manager confirmation and failed writes preserve both roots', () async {
    final portable = '${root.path}/portable/config/preferences.json';
    final installed = '${root.path}/user/Sidravia/preferences.json';
    final initial = FileGuiSettingsStore(portable);
    await initial.read();
    await initial.save(
      const GuiSettings(appearanceMode: GuiAppearanceMode.dark),
    );
    final original = File(portable).readAsBytesSync();
    var confirms = 0;
    final guarded = FileGuiSettingsStore(
      portable,
      confirmWrite: () async {
        if (++confirms == 1) throw const FormatException('layout_conflict');
      },
    );
    expect((await guarded.read())?.appearanceMode, GuiAppearanceMode.dark);
    expect(confirms, 0);
    const updated = GuiSettings(appearanceMode: GuiAppearanceMode.light);
    await expectLater(guarded.save(updated), throwsFormatException);
    expect(File(portable).readAsBytesSync(), original);
    expect(File(installed).existsSync(), isFalse);
    await guarded.save(updated);
    await guarded.save(updated);
    expect(confirms, 2);
    expect(
      (await FileGuiSettingsStore(portable).read())?.appearanceMode,
      GuiAppearanceMode.light,
    );
    expect(File(installed).existsSync(), isFalse);
  });
  test(
    'missing default and new file storage restores last selection',
    () async {
      final path = '${root.path}/config/preferences.json';
      final store = FileGuiSettingsStore(path);
      expect(await store.read(), isNull);
      await store.save(
        const GuiSettings(appearanceMode: GuiAppearanceMode.dark),
      );
      expect(
        (await FileGuiSettingsStore(path).read())?.appearanceMode,
        GuiAppearanceMode.dark,
      );
      expect(
        (await FileGuiSettingsStore(path).read())?.diagnosticsExpanded,
        false,
      );
      await store.save(
        const GuiSettings(
          appearanceMode: GuiAppearanceMode.system,
          diagnosticsExpanded: true,
        ),
      );
      final restored = await FileGuiSettingsStore(path).read();
      expect(restored?.appearanceMode, GuiAppearanceMode.system);
      expect(restored?.diagnosticsExpanded, true);
      expect(
        File(path).readAsStringSync(),
        encodeGuiSettings(
          const GuiSettings(
            appearanceMode: GuiAppearanceMode.system,
            diagnosticsExpanded: true,
          ),
        ),
      );
    },
  );

  test(
    'valid schema v1 migrates appearance and defaults diagnostics closed',
    () async {
      final path = '${root.path}/preferences.json';
      File(path)
          .writeAsStringSync('{"schemaVersion":1,"appearanceMode":"dark"}');
      final store = FileGuiSettingsStore(path);
      final migrated = await store.read();
      expect(migrated?.appearanceMode, GuiAppearanceMode.dark);
      expect(migrated?.diagnosticsExpanded, false);
      expect(migrated?.closeBehavior, GuiCloseBehavior.hideToTray);
      expect(migrated?.startHidden, false);
      expect(
        File(path).readAsStringSync(),
        '{"schemaVersion":1,"appearanceMode":"dark"}',
      );
      await store.save(
        const GuiSettings(
          appearanceMode: GuiAppearanceMode.dark,
          diagnosticsExpanded: true,
        ),
      );
      final restored = await FileGuiSettingsStore(path).read();
      expect(restored?.appearanceMode, GuiAppearanceMode.dark);
      expect(restored?.diagnosticsExpanded, true);
      expect(File(path).readAsStringSync(), contains('"schemaVersion":6'));
      expect(
        File(path).readAsStringSync(),
        contains('"diagnosticsExpanded":true'),
      );
    },
  );

  test('v2 keeps theme and fold without rewriting and defaults desktop fields', () async {
    final path = '${root.path}/preferences.json';
    const source =
        '{"schemaVersion":2,"appearanceMode":"light","diagnosticsExpanded":true}';
    File(path).writeAsStringSync(source);
    final settings = await FileGuiSettingsStore(path).read();
    expect(settings?.appearanceMode, GuiAppearanceMode.light);
    expect(settings?.diagnosticsExpanded, true);
    expect(settings?.closeBehavior, GuiCloseBehavior.hideToTray);
    expect(settings?.startHidden, false);
    expect(File(path).readAsStringSync(), source);
  });
  test('current schema roundtrip and missing owner defaults', () async {
    final owner = GuiPreferences();
    await owner.initialize();
    expect(owner.closeBehavior, GuiCloseBehavior.hideToTray);
    expect(owner.startHidden, false);
    expect(
      owner.announcementFrequency,
      GuiAnnouncementFrequency.dailyFirstConnection,
    );
    expect(
      owner.hiddenAnnouncementBehavior,
      GuiHiddenAnnouncementBehavior.notify,
    );
    expect(owner.lastAutomaticAnnouncementDate, isNull);
    owner.dispose();
    const settings = GuiSettings(
      appearanceMode: GuiAppearanceMode.dark,
      diagnosticsExpanded: true,
      closeBehavior: GuiCloseBehavior.exit,
      startHidden: true,
    );
    final restored = decodeGuiSettings(encodeGuiSettings(settings));
    expect(restored.appearanceMode, settings.appearanceMode);
    expect(restored.diagnosticsExpanded, true);
    expect(restored.closeBehavior, GuiCloseBehavior.exit);
    expect(restored.startHidden, true);
  });
  test('separate process reload persists all four preferences', () async {
    final path = '${root.path}/preferences.json';
    final first = await Process.run('dart', [
      'run',
      'test/preferences/settings_persistence_process.dart',
      path,
      'dark',
      'true',
      'exit',
      'true',
    ]);
    expect(first.exitCode, 0, reason: '${first.stderr}');
    final second = await Process.run('dart', [
      'run',
      'test/preferences/settings_persistence_process.dart',
      path,
    ]);
    expect(second.exitCode, 0, reason: '${second.stderr}');
    final result = jsonDecode(second.stdout as String) as Map<String, dynamic>;
    expect(result['initial'], 'dark');
    expect(result['initialDiagnosticsExpanded'], true);
    expect(result['initialCloseBehavior'], 'exit');
    expect(result['initialStartHidden'], true);
    expect(result['restoredCloseBehavior'], 'exit');
    expect(result['restoredStartHidden'], true);
  });

  test('invalid damaged and future data preserved without overwrite', () async {
    for (final text in [
      'broken',
      '{"schemaVersion":4,"appearanceMode":"dark"}',
      ...[
        {'closeBehavior': 'unknown', 'startHidden': false},
        {'closeBehavior': true, 'startHidden': false},
        {'closeBehavior': 'exit', 'startHidden': 'true'},
        {'closeBehavior': 'exit', 'startHidden': true, 'other': false},
      ].map(
        (fields) => jsonEncode({
          'schemaVersion': 3,
          'appearanceMode': 'dark',
          'diagnosticsExpanded': true,
          ...fields,
        }),
      ),
      '{}',
      '{"schemaVersion":3,"appearanceMode":"dark","diagnosticsExpanded":false}',
      '{"schemaVersion":1,"appearanceMode":false}',
      '{"schemaVersion":1,"appearanceMode":"invalid"}',
      '{"schemaVersion":1,"appearanceMode":"light","autoReconnect":true}',
      '{"schemaVersion":2,"appearanceMode":"dark"}',
      '{"schemaVersion":2,"appearanceMode":"dark","diagnosticsExpanded":"true"}',
      '{"schemaVersion":2,"appearanceMode":"dark","diagnosticsExpanded":false,"other":true}',
    ]) {
      final path = '${root.path}/preferences.json';
      final file = File(path)..writeAsStringSync(text);
      final store = FileGuiSettingsStore(path);
      await expectLater(store.read(), throwsFormatException);
      await expectLater(
        store.save(const GuiSettings(appearanceMode: GuiAppearanceMode.light)),
        throwsStateError,
      );
      expect(file.readAsStringSync(), text);
    }
  });
  test(
    'replacement failure preserves old bytes and cleans temporary',
    () async {
      final path = '${root.path}/preferences.json';
      const oldSettings = GuiSettings(
        appearanceMode: GuiAppearanceMode.light,
        diagnosticsExpanded: true,
      );
      const newSettings = GuiSettings(
        appearanceMode: GuiAppearanceMode.dark,
        diagnosticsExpanded: true,
      );
      final old = encodeGuiSettings(oldSettings);
      File(path).writeAsStringSync(old);
      final store = FileGuiSettingsStore(
        path,
        replace: (source, destination) async {
          expect(await source.readAsString(), encodeGuiSettings(newSettings));
          throw const FileSystemException('replacement denied');
        },
      );
      await store.read();
      await expectLater(
        store.save(newSettings),
        throwsA(isA<FileSystemException>()),
      );
      expect(File(path).readAsStringSync(), old);
      expect(root.listSync().length, 1);
    },
  );
  test(
    'unwritable parent preserves installed old data; no fallback directory',
    () async {
      final dir = Directory('${root.path}/readonly')..createSync();
      final path = '${dir.path}/preferences.json';
      const settings = GuiSettings(appearanceMode: GuiAppearanceMode.light);
      File(path).writeAsStringSync(encodeGuiSettings(settings));
      if (!Platform.isWindows) {
        Process.runSync('chmod', ['555', dir.path]);
      }
      final store = FileGuiSettingsStore(path);
      await store.read();
      if (!Platform.isWindows) {
        try {
          await expectLater(
            store.save(
              const GuiSettings(appearanceMode: GuiAppearanceMode.dark),
            ),
            throwsA(isA<FileSystemException>()),
          );
          expect(File(path).readAsStringSync(), encodeGuiSettings(settings));
        } finally {
          Process.runSync('chmod', ['755', dir.path]);
        }
      }
    },
  );
}
