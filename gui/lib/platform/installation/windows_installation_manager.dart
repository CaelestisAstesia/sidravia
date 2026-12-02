import 'dart:io';

import '../integration_failure.dart';
import '../update/package_update_checker.dart';
import '../update/update_check_process.dart';
import '../update/update_check_response.dart';
import '../update/update_release_version.dart';
import 'data_cleanup.dart';
import 'installation_manager.dart';
import 'manager_process.dart';

class WindowsInstallationManager
    implements InstallationManager, PackageUpdateChecker, DataCleanupManager {
  WindowsInstallationManager(this._updateCheck);

  final UpdateCheckProcess _updateCheck;
  final _managerProcess = ManagerProcess();
  bool _busy = false;
  bool _closed = false;

  @override
  bool get supportsUpdateCheck => !_closed;

  @override
  bool get usesSystemPackageManager => false;

  @override
  Future<PackageUpdate> checkUpdate() async {
    if (_closed) throw const IntegrationFailure('检查更新已取消。');
    final (:code, :output) = await _updateCheck.run(
      _updateExecutable('sidraviamanager.exe'),
    );
    if (_closed) throw const IntegrationFailure('检查更新已取消。');
    if (output.isEmpty) {
      throw const IntegrationFailure('无法运行更新检查，请检查安装是否完整。');
    }
    try {
      return decodeUpdateCheckResponse(code, output);
    } on IntegrationFailure {
      rethrow;
    } on Object {
      throw const IntegrationFailure('无法检查更新，请检查安装是否完整。');
    }
  }

  String _updateExecutable(String name) =>
      File(Platform.resolvedExecutable).parent.uri.resolve(name).toFilePath();

  @override
  Future<void> installUpdate(String candidateId) {
    if (_closed) throw const IntegrationFailure('更新操作已取消。');
    return _updateCheck.install(
      executable: _updateExecutable('sidraviaupdater.exe'),
      downloader: _updateExecutable('sidraviaupdater.exe'),
      candidateId: candidateId,
    );
  }

  @override
  Future<void> openReleasePage(String version) async {
    const failure = IntegrationFailure('无法打开浏览器。');
    if (_closed) throw failure;
    final url = releasePageUrl(version);
    if (url == null) throw failure;
    try {
      final result = await Process.run('cmd.exe', ['/c', 'start', '', url]);
      if (result.exitCode != 0) throw failure;
    } on ProcessException {
      throw failure;
    }
  }

  @override
  Future<IntegrationStatus> status() async =>
      IntegrationStatus.decode(await _run(const ['status']));
  @override
  Future<void> change(IntegrationChange change) async {
    decodeManagerResponse(await _run(change.managerArguments));
  }

  Future<String> _run(List<String> args, {bool cleanup = false}) async {
    if (_busy || _closed) {
      throw const IntegrationFailure('维护操作正在进行或已取消。');
    }
    _busy = true;
    try {
      final (:code, :output) = await _managerProcess.run(
        _updateExecutable('sidraviamanager.exe'),
        args,
        timeout: const Duration(seconds: 45),
      );
      if (cleanup) {
        if (decodeManagerEnvelope(output)['ok'] != (code == 0)) {
          throw const IntegrationFailure('维护工具退出状态与结果不一致。');
        }
      } else if (code != 0) {
        decodeManagerResponse(output);
        throw const IntegrationFailure('维护操作未成功完成。');
      }
      return output;
    } finally {
      _busy = false;
    }
  }

  @override
  Future<DataCleanupPreview?> previewCleanup() async =>
      DataCleanupPreview.decode(await _runCleanup(const ['cleanup', 'status']));

  @override
  Future<void> applyCleanup(String confirmation) async {
    requireCleanupSuccess(
      await _runCleanup(['cleanup', 'apply', '--confirm', confirmation]),
    );
  }

  Future<Map<String, dynamic>> _runCleanup(List<String> args) async =>
      decodeManagerEnvelope(await _run(args, cleanup: true));

  @override
  Future<void> close() async {
    _closed = true;
    await Future.wait<void>([_managerProcess.close(), _updateCheck.cancel()]);
  }
}
