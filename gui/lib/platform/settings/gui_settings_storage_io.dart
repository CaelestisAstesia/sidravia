import 'dart:convert';
import 'dart:developer' as developer;
import 'dart:io';
import 'dart:math';

import 'package:sidravia_gui/preferences/gui_settings.dart';

import '../installation/installation_manager.dart';
import '../installation/manager_process.dart';
import '../paths/linux_user_directories.dart';
import '../paths/product_namespace.dart';
import 'gui_settings_backup_io.dart';

bool get usesDesktopLayoutDescription => Platform.isLinux || Platform.isWindows;

bool get needsPrivateGuiDirectory => Platform.isAndroid || Platform.isIOS;

bool _missing(FileSystemException error) =>
    [2, 3].contains(error.osError?.errorCode);

class GuiSettingsLocation {
  const GuiSettingsLocation(this.mode, this.namespace, this.path);
  final String mode, namespace, path;
}

String _join(String root, String suffix) =>
    '$root${root.endsWith(Platform.pathSeparator) ? '' : Platform.pathSeparator}$suffix';

GuiSettingsLocation resolveWindowsGuiSettings({
  required String executable,
  required String? userConfigRoot,
  String namespace = '',
  required String description,
}) {
  if (validateProductNamespace(namespace) == null) {
    throw const FormatException('Invalid namespace');
  }
  final directory = File(executable).parent;
  if (!directory.isAbsolute) {
    throw const FormatException('Executable directory must be absolute');
  }
  final exeRoot = File.fromUri(
    directory.uri.normalizePath().resolve('__path_anchor__'),
  ).parent.path;
  final portable = switch (description) {
    'sidravia-layout-v1 portable core\n' ||
    'sidravia-layout-v1 portable gui\n' => true,
    'sidravia-layout-v1 installed\n' ||
    'sidravia-layout-v1 development\n' => false,
    _ => throw const FormatException('layout_invalid'),
  };
  String root;
  if (portable) {
    root = _join(
      exeRoot,
      namespace.isEmpty
          ? 'config'
          : 'namespaces${Platform.pathSeparator}$namespace',
    );
  } else {
    if (userConfigRoot == null || !Directory(userConfigRoot).isAbsolute) {
      throw const FormatException('User configuration root is unavailable');
    }
    root = _join(
      File.fromUri(
        Directory(userConfigRoot).uri
            .normalizePath()
            .resolve('__path_anchor__'),
      ).parent.path,
      'Sidravia',
    );
    if (namespace.isNotEmpty) {
      root = _join(root, 'namespaces${Platform.pathSeparator}$namespace');
    }
  }
  return GuiSettingsLocation(
    portable ? 'portable' : 'installed',
    namespace,
    _join(root, 'preferences.json'),
  );
}

/// Linux uses the same Sidravia configuration root and layout description as CTL.
/// Relative XDG_CONFIG_HOME is invalid per XDG; fall back to HOME/.config.
GuiSettingsLocation resolveLinuxGuiSettings({
  required String executable,
  required Map<String, String> environment,
  String namespace = '',
  required String description,
}) {
  final override = linuxUserConfigOverride(environment);
  final home = override == null ? linuxUserHome(environment) : null;
  return resolveWindowsGuiSettings(
    executable: executable,
    userConfigRoot: override ?? (home == null ? null : '$home/.config'),
    namespace: namespace,
    description: description,
  );
}

({GuiSettingsStore store, bool portable}) createPlatformGuiSettingsStore({
  String namespace = '',
  String? privateDirectory,
  String? desktopDescription,
}) {
  if (usesDesktopLayoutDescription) {
    final description = desktopDescription;
    if (description == null) throw const FormatException('layout_missing');
    final executable = Platform.resolvedExecutable;
    final location = Platform.isLinux
        ? resolveLinuxGuiSettings(
            executable: executable,
            environment: Platform.environment,
            namespace: namespace,
            description: description,
          )
        : resolveWindowsGuiSettings(
            executable: executable,
            userConfigRoot: Platform.environment['APPDATA'],
            namespace: namespace,
            description: description,
          );
    final manager = _join(
      File(executable).parent.path,
      Platform.isWindows ? 'sidraviamanager.exe' : 'sidraviamanager',
    );
    return (
      portable: location.mode == 'portable',
      store: FileGuiSettingsStore(
        location.path,
        coordinateCleanup: location.mode == 'installed' && namespace.isEmpty,
        confirmWrite: () => _confirmLayout(manager, location.mode),
      ),
    );
  }
  if (needsPrivateGuiDirectory &&
      privateDirectory != null &&
      Directory(privateDirectory).isAbsolute) {
    if (validateProductNamespace(namespace) == null) {
      throw const FormatException('Invalid namespace');
    }
    final root = namespace.isEmpty
        ? privateDirectory
        : '$privateDirectory/namespaces/$namespace';
    return (
      portable: false,
      store: FileGuiSettingsStore('$root/preferences.json'),
    );
  }
  throw UnsupportedError(
    'GUI preference storage is unsupported on this platform',
  );
}

Future<void> _confirmLayout(String manager, String dataMode) async {
  final process = ManagerProcess();
  try {
    final (:code, :output) = await process.run(
      manager,
      const ['status', '--layout'],
      timeout: const Duration(seconds: 5),
      // Linux manager handles SIGTERM cooperatively. The read-only query
      // needs a short bound before the process runner escalates.
      terminationGrace: Platform.isLinux
          ? const Duration(seconds: 1)
          : Duration.zero,
    );
    final response = requireIntegrationResponse(
      decodeManagerEnvelope(output),
      requiredCapabilities: const [],
    );
    final installation = response['installation'];
    if (code != 0 ||
        installation is! Map<String, dynamic> ||
        installation['dataMode'] != dataMode) {
      throw const FormatException('layout_confirmation_failed');
    }
  } finally {
    await process.close();
  }
}

GuiSettingsStore createIsolatedGuiSettingsStore(String directory) {
  if (!Directory(directory).isAbsolute) {
    throw const FormatException('Demo directory must be absolute');
  }
  return FileGuiSettingsStore(
    '$directory${Platform.pathSeparator}preferences.json',
  );
}

/// Owns only preferences.json; never opens the configuration/credential files.
class FileGuiSettingsStore implements GuiSettingsStore {
  FileGuiSettingsStore(
    this.path, {
    Future<void> Function(File, String)? replace,
    this._confirmWrite,
    this.coordinateCleanup = false,
  }) : _replace =
           replace ??
           ((source, destination) async {
             await source.rename(destination);
           });
  final String path;
  final bool coordinateCleanup;
  String? _expectedSettings;
  ({File file, String source})? _legacy;
  String? _cleanupGeneration;
  Future<void> Function()? _confirmWrite;
  final Future<void> Function(File, String) _replace;
  bool _loaded = false, _writable = false;
  List<int>? _migrationOriginal;
  File? _migrationBackup;
  @override
  bool get persistent => true;
  void _checkType() {
    final kind = FileSystemEntity.typeSync(path, followLinks: false);
    if (kind != FileSystemEntityType.file &&
        kind != FileSystemEntityType.notFound) {
      throw const FormatException('GUI settings must be a regular file');
    }
  }

  @override
  Future<GuiSettings?> read() async {
    _loaded = true;
    _writable = false;
    _migrationOriginal = null;
    _migrationBackup = null;
    _expectedSettings = null;
    _legacy = null;
    if (coordinateCleanup) {
      final lock = File('$path.lock');
      final type = FileSystemEntity.typeSync(lock.path, followLinks: false);
      if (type != FileSystemEntityType.file &&
          type != FileSystemEntityType.notFound) {
        throw const FormatException('Invalid GUI settings lock');
      }
      _cleanupGeneration = '';
      if (type == FileSystemEntityType.file) {
        final reader = await lock.open();
        try {
          await reader.lock(FileLock.blockingShared, 0, 1);
          _cleanupGeneration = ascii.decode(await reader.read(33));
        } finally {
          await reader.close();
        }
      }
    }
    _checkType();
    try {
      final current = File(path);
      final previous = File(
        '${current.parent.path}${Platform.pathSeparator}gui-settings.json',
      );
      final fallback =
          current.uri.pathSegments.last == 'preferences.json' &&
          !await current.exists();
      if (fallback) {
        final kind = await FileSystemEntity.type(
          previous.path,
          followLinks: false,
        );
        if (kind != FileSystemEntityType.notFound &&
            kind != FileSystemEntityType.file) {
          throw const FormatException('Invalid legacy GUI settings');
        }
      }
      final original = await (fallback ? previous : current).readAsBytes();
      final source = utf8.decode(original);
      if (fallback) _legacy = (file: previous, source: source);
      if (coordinateCleanup && !fallback) _expectedSettings = source;
      final settings = decodeGuiSettings(source);
      // The codec has already validated the version. Only pre-notification
      // settings need the legacy migration backup.
      final version =
          (jsonDecode(source) as Map<String, dynamic>)['schemaVersion'] as int;
      if (!fallback && version < 6) {
        _migrationOriginal = original;
      }
      _writable = true;
      return settings;
    } on FileSystemException catch (error) {
      if (!_missing(error)) rethrow;
      _writable = true;
      return null;
    }
  }

  @override
  Future<void> save(GuiSettings settings) async {
    if (!_loaded || !_writable) {
      throw StateError('GUI settings are read-only after load failure');
    }
    await _confirmWrite?.call();
    _confirmWrite = null;
    final file = File(path);
    await file.parent.create(recursive: true);
    RandomAccessFile? lock;
    try {
      if (coordinateCleanup) {
        final lockFile = File('$path.lock');
        final type = FileSystemEntity.typeSync(
          lockFile.path,
          followLinks: false,
        );
        if (type != FileSystemEntityType.file &&
            type != FileSystemEntityType.notFound) {
          throw const FormatException('Invalid GUI settings lock');
        }
        lock = await lockFile.open(mode: FileMode.append);
        await lock.lock(FileLock.exclusive, 0, 1);
        await lock.setPosition(0);
        final generation = ascii.decode(await lock.read(33));
        if (generation != _cleanupGeneration) {
          throw StateError('GUI settings were cleared since they were loaded');
        }
        _checkType();
        final current = await file.exists() ? await file.readAsString() : null;
        if (current != _expectedSettings) {
          throw StateError('GUI settings changed since they were loaded');
        }
      }
      await _save(file, settings);
    } finally {
      await lock?.close();
    }
  }

  Future<void> _verifyLegacy(({File file, String source}) legacy) async {
    if (await FileSystemEntity.type(path, followLinks: false) !=
            FileSystemEntityType.notFound ||
        await FileSystemEntity.type(legacy.file.path, followLinks: false) !=
            FileSystemEntityType.file ||
        await legacy.file.readAsString() != legacy.source) {
      _writable = false;
      throw StateError('Preference migration conflict');
    }
  }

  Future<void> _save(File file, GuiSettings settings) async {
    _checkType();
    final legacy = _legacy;
    if (legacy != null) {
      await _verifyLegacy(legacy);
    }
    final original = _migrationOriginal;
    if (original != null) {
      if (base64Encode(await file.readAsBytes()) != base64Encode(original)) {
        _writable = false;
        throw StateError('GUI settings changed before migration');
      }
      var backup = _migrationBackup;
      final backupType = backup == null
          ? FileSystemEntityType.notFound
          : await FileSystemEntity.type(backup.path, followLinks: false);
      if (backupType == FileSystemEntityType.notFound) {
        final random = Random.secure();
        final id = List.generate(
          16,
          (_) => random.nextInt(256),
        ).map((value) => value.toRadixString(16).padLeft(2, '0')).join();
        backup = File(
          '${file.parent.path}${Platform.pathSeparator}.preferences.backup-$id.json',
        );
        // Keep the exact old settings until replacement succeeds.
        await preserveGuiSettingsFile(file, backup);
        _migrationBackup = backup;
      } else if (backupType != FileSystemEntityType.file) {
        throw StateError('GUI settings migration backup is not a regular file');
      }
      if (base64Encode(await backup!.readAsBytes()) != base64Encode(original)) {
        _writable = false;
        throw StateError('GUI settings changed while making backup');
      }
    }
    final temporary = File(
      '${file.parent.path}${Platform.pathSeparator}.preferences.${List.generate(16, (_) => Random.secure().nextInt(256).toRadixString(16).padLeft(2, '0')).join()}.tmp',
    );
    await temporary.create(exclusive: true);
    try {
      final encoded = encodeGuiSettings(settings);
      await temporary.writeAsString(encoded, flush: true);
      _checkType();
      if (original != null &&
          base64Encode(await file.readAsBytes()) != base64Encode(original)) {
        _writable = false;
        throw StateError('GUI settings changed during migration');
      }
      // Dart 3.13 Windows File.rename uses MoveFileExW REPLACE_EXISTING |
      // WRITE_THROUGH. Same-directory replacement never pre-deletes the target.
      if (legacy != null) {
        await _verifyLegacy(legacy);
      }
      await _replace(temporary, path);
      _legacy = null;
      if (coordinateCleanup) _expectedSettings = encoded;
      _migrationOriginal = null;
      final backup = _migrationBackup;
      _migrationBackup = null;
      if (backup != null && original != null) {
        await _removeMigrationBackup(file, encoded, backup, original);
      }
    } finally {
      if (await temporary.exists()) await temporary.delete();
    }
  }

  Future<void> _removeMigrationBackup(
    File file,
    String encoded,
    File backup,
    List<int> original,
  ) async {
    try {
      final type = await FileSystemEntity.type(backup.path, followLinks: false);
      if (type == FileSystemEntityType.notFound) return;
      if (type == FileSystemEntityType.file &&
          base64Encode(await file.readAsBytes()) ==
              base64Encode(utf8.encode(encoded)) &&
          base64Encode(await backup.readAsBytes()) == base64Encode(original)) {
        await backup.delete();
        return;
      }
    } on FileSystemException {
      // Report the retained backup without invalidating the completed save.
    }
    developer.log(
      'GUI settings migration backup cleanup could not be completed',
    );
  }
}
