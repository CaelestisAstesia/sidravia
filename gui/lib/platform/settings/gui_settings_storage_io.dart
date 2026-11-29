import 'dart:io';

import '../paths/linux_user_directories.dart';
import '../paths/product_namespace.dart';

import 'dart:math';
import 'dart:convert';

import 'package:sidravia_gui/application/preferences/gui_settings.dart';

import 'gui_settings_backup_io.dart';

bool get needsPrivateGuiDirectory => Platform.isAndroid || Platform.isIOS;

bool _missing(FileSystemException error) =>
    [2, 3].contains(error.osError?.errorCode);

class GuiSettingsLocation {
  const GuiSettingsLocation(this.mode, this.namespace, this.path);
  final String mode, namespace, path;
}

// Dart's stat/type APIs can collapse OS errors to notFound. Listing the
// parent preserves access failures and identifies links without following them.
String _readLayoutDescription(String path) {
  File? description;
  for (final entry in File(path).parent.listSync(followLinks: false)) {
    final name = entry.uri.pathSegments
        .where((segment) => segment.isNotEmpty)
        .last;
    final leaf = Platform.isWindows ? name.toLowerCase() : name;
    if (leaf == 'sidravia.portable') {
      throw const FormatException('layout_legacy_or_mixed');
    }
    if (leaf == 'sidravia.layout') {
      if (entry is! File) throw const FormatException('layout_invalid');
      description = entry;
    }
  }
  if (description == null) throw const FormatException('layout_missing');
  final info = description.statSync();
  if (info.type != FileSystemEntityType.file ||
      (info.mode & 0xf000) != 0x8000 ||
      info.size > 256) {
    throw const FormatException('layout_invalid');
  }
  final file = description.openSync();
  try {
    return ascii.decode(file.readSync(257));
  } finally {
    file.closeSync();
  }
}

String _join(String root, String suffix) =>
    '$root${root.endsWith(Platform.pathSeparator) ? '' : Platform.pathSeparator}$suffix';

GuiSettingsLocation resolveWindowsGuiSettings({
  required String executable,
  required String? userConfigRoot,
  String namespace = '',
  String Function(String)? readDescription,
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
  final description = (readDescription ?? _readLayoutDescription)(
    _join(exeRoot, 'sidravia.layout'),
  );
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
    _join(root, 'gui-settings.json'),
  );
}

/// Linux uses the same Sidravia configuration root and layout description as CTL.
/// Relative XDG_CONFIG_HOME is invalid per XDG; fall back to HOME/.config.
GuiSettingsLocation resolveLinuxGuiSettings({
  required String executable,
  required Map<String, String> environment,
  String namespace = '',
  String Function(String)? readDescription,
}) {
  final override = linuxUserConfigOverride(environment);
  final home = override == null ? linuxUserHome(environment) : null;
  return resolveWindowsGuiSettings(
    executable: executable,
    userConfigRoot: override ?? (home == null ? null : '$home/.config'),
    namespace: namespace,
    readDescription: readDescription,
  );
}

GuiSettingsStore createPlatformGuiSettingsStore({
  String namespace = '',
  String? privateDirectory,
}) {
  if (Platform.isLinux || Platform.isWindows) {
    final executable = Platform.resolvedExecutable;
    final location = Platform.isLinux
        ? resolveLinuxGuiSettings(
            executable: executable,
            environment: Platform.environment,
            namespace: namespace,
          )
        : resolveWindowsGuiSettings(
            executable: executable,
            userConfigRoot: Platform.environment['APPDATA'],
            namespace: namespace,
          );
    final manager = _join(
      File(executable).parent.path,
      Platform.isWindows ? 'sidraviamanager.exe' : 'sidraviamanager',
    );
    return FileGuiSettingsStore(
      location.path,
      confirmWrite: () async {
        final result = await Process.run(manager, const [
          'status',
          '--layout',
        ]).timeout(const Duration(seconds: 5));
        final response = jsonDecode(result.stdout as String);
        if (result.exitCode != 0 ||
            response is! Map<String, dynamic> ||
            response['version'] != 1 ||
            response['ok'] != true ||
            response['installation'] is! Map<String, dynamic> ||
            response['installation']['dataMode'] != location.mode) {
          throw const FormatException('layout_confirmation_failed');
        }
      },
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
    return FileGuiSettingsStore('$root/gui-settings.json');
  }
  throw UnsupportedError(
    'GUI preference storage is unsupported on this platform',
  );
}

GuiSettingsStore createIsolatedGuiSettingsStore(String directory) {
  if (!Directory(directory).isAbsolute) {
    throw const FormatException('Demo directory must be absolute');
  }
  return FileGuiSettingsStore(
    '$directory${Platform.pathSeparator}gui-settings.json',
  );
}

/// Owns only gui-settings.json; never opens the configuration/credential files.
class FileGuiSettingsStore implements GuiSettingsStore {
  FileGuiSettingsStore(
    this.path, {
    Future<void> Function(File, String)? replace,
    Future<void> Function()? confirmWrite,
  }) : _confirmWrite = confirmWrite,
       _replace =
           replace ??
           ((source, destination) async {
             await source.rename(destination);
           });
  final String path;
  Future<void> Function()? _confirmWrite;
  final Future<void> Function(File, String) _replace;
  bool _loaded = false, _writable = false;
  List<int>? _migrationOriginal;
  bool _migrationBackupCreated = false;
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
    _migrationBackupCreated = false;
    _checkType();
    try {
      final original = await File(path).readAsBytes();
      final source = utf8.decode(original);
      final settings = decodeGuiSettings(source);
      if ((jsonDecode(source) as Map<String, dynamic>)['schemaVersion'] != 6) {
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
    _checkType();
    final file = File(path);
    final original = _migrationOriginal;
    if (original != null) {
      if (base64Encode(await file.readAsBytes()) != base64Encode(original)) {
        _writable = false;
        throw StateError('GUI settings changed before migration');
      }
      if (!_migrationBackupCreated) {
        final random = Random.secure();
        final id = List.generate(
          16,
          (_) => random.nextInt(256),
        ).map((value) => value.toRadixString(16).padLeft(2, '0')).join();
        final backup = File(
          '${file.parent.path}${Platform.pathSeparator}.sidravia-gui-migration-$id.json',
        );
        // The GUI owns only non-secret preferences. Keep the exact old bytes so
        // an old GUI can restore them; never convert a failed load to defaults.
        await preserveGuiSettingsFile(file, backup);
        if (base64Encode(await backup.readAsBytes()) !=
            base64Encode(original)) {
          _writable = false;
          throw StateError('GUI settings changed while making backup');
        }
        _migrationBackupCreated = true;
      }
    }
    await file.parent.create(recursive: true);
    final temporary = File(
      '$path.$pid.${Random.secure().nextInt(1 << 32)}.tmp',
    );
    await temporary.create(exclusive: true);
    try {
      await temporary.writeAsString(encodeGuiSettings(settings), flush: true);
      _checkType();
      if (original != null &&
          base64Encode(await file.readAsBytes()) != base64Encode(original)) {
        _writable = false;
        throw StateError('GUI settings changed during migration');
      }
      // Dart 3.13 Windows File.rename uses MoveFileExW REPLACE_EXISTING |
      // WRITE_THROUGH. Same-directory replacement never pre-deletes the target.
      await _replace(temporary, path);
      _migrationOriginal = null;
    } finally {
      if (await temporary.exists()) await temporary.delete();
    }
  }
}
