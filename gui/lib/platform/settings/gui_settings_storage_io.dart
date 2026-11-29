import 'dart:convert';
import 'dart:io';
import 'dart:math';
import 'dart:typed_data';

import 'package:sidravia_gui/application/preferences/gui_settings.dart';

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
    _join(root, 'gui-settings.json'),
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

GuiSettingsStore createPlatformGuiSettingsStore({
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
    return FileGuiSettingsStore(
      location.path,
      confirmWrite: () => _confirmLayout(manager, location.mode),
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

Future<void> _confirmLayout(String manager, String dataMode) async {
  final child = await Process.start(manager, const ['status', '--layout']);
  final bytes = BytesBuilder(copy: false);
  var exited = false;
  final exit = child.exitCode.then((code) {
    exited = true;
    return code;
  });
  Future<void> collect() async {
    await for (final chunk in child.stdout) {
      if (bytes.length + chunk.length > 4096) {
        throw const FormatException('layout_confirmation_failed');
      }
      bytes.add(chunk);
    }
  }

  try {
    await Future.wait<void>([
      exit.then<void>((_) {}),
      child.stdin.close().then<void>((_) {}),
      collect(),
      child.stderr.drain<void>(),
    ], eagerError: true).timeout(const Duration(seconds: 5));
    final response = jsonDecode(utf8.decode(bytes.takeBytes()));
    if (await exit != 0 ||
        response is! Map<String, dynamic> ||
        response['version'] != 1 ||
        response['ok'] != true ||
        response['installation'] is! Map<String, dynamic> ||
        response['installation']['dataMode'] != dataMode) {
      throw const FormatException('layout_confirmation_failed');
    }
  } finally {
    if (!exited) {
      child.kill(ProcessSignal.sigkill);
      await exit;
    }
  }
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
    this._confirmWrite,
  }) : _replace =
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
