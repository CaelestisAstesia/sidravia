import 'dart:convert';

import '../integration_failure.dart';
import 'package_update_checker.dart';
import 'update_release_version.dart';

const _cacheUnavailable = '更新缓存不可用，请检查缓存目录和权限。';

PackageUpdate decodeUpdateCheckResponse(int exitCode, String output) {
  final response = jsonDecode(output);
  if (response is! Map<String, dynamic> || response['schemaVersion'] != 1) {
    throw const FormatException();
  }
  final code = response['code'];
  if (code is! String || code.isEmpty) throw const FormatException();
  if (response['ok'] == false && code != 'ok') {
    throw IntegrationFailure(switch (code) {
      'cache_unavailable' => _cacheUnavailable,
      'rate_limited' => 'GitHub 请求受限，请稍后重试。',
      'update_busy' => '正在执行另一项更新操作，请稍后重试。',
      'maintenance_active' => '安装或更新正在进行，请稍后重试。',
      'timeout' => '检查更新超时，请重试。',
      'source_unavailable' => '暂时无法访问更新来源，请稍后重试',
      'incomplete_query' => '未能获取完整的版本信息，请稍后重试',
      'no_compatible_release' => '未找到适用于当前安装的更新包',
      _ => '无法检查更新，请稍后重试。',
    });
  }
  if (exitCode != 0 || response['ok'] != true || code != 'ok') {
    throw const FormatException();
  }
  final check =
      (response['result'] as Map<String, dynamic>)['check']
          as Map<String, dynamic>;
  final state = switch (check['state']) {
    'available' => UpdateCheckState.available,
    'up_to_date' => UpdateCheckState.upToDate,
    'ahead_of_channel' => UpdateCheckState.aheadOfChannel,
    'no_compatible_release' => UpdateCheckState.noCompatibleRelease,
    _ => throw const FormatException(),
  };
  final candidate = check['candidate'] as Map<String, dynamic>?;
  final version = candidate?['version'] as String?;
  if (state == UpdateCheckState.available &&
      (version == null || !validReleaseVersion(version))) {
    throw const FormatException();
  }
  final canApply = candidate?['canApply'] as bool? ?? false;
  final id = candidate?['id'] as String?;
  if (state == UpdateCheckState.available &&
      canApply &&
      (id == null || !_candidateId.hasMatch(id))) {
    throw const FormatException();
  }
  return PackageUpdate(
    state: state,
    version: version,
    notes: candidate?['notes'] as String? ?? '',
    installCandidateId: state == UpdateCheckState.available && canApply
        ? id
        : null,
  );
}

final _candidateId = RegExp(r'^[1-9][0-9]{0,18}:[1-9][0-9]{0,18}$');

const _unknownInstall = IntegrationFailure('更新结果尚未确认，请重新打开应用，核对已安装版本。');

void requireUpdateOperationResponse(
  int? exitCode,
  String output, {
  required bool installing,
}) {
  final unknown = installing
      ? _unknownInstall
      : const IntegrationFailure('无法确认更新包是否下载完成。');
  final Object? response;
  try {
    response = jsonDecode(output);
  } on FormatException {
    throw unknown;
  }
  if (response is! Map<String, dynamic> || response['schemaVersion'] != 1) {
    throw unknown;
  }
  final code = response['code'];
  // The detached updater publishes a completed protocol response over stdout.
  if ((exitCode == null || exitCode == 0) && response['ok'] == true) {
    if (code == (installing ? 'handed_over' : 'ok')) return;
    throw unknown;
  }
  if (response['ok'] != false || code is! String || code == 'ok') {
    throw unknown;
  }
  throw IntegrationFailure(switch (code) {
    'candidate_changed' => '可用版本已变化，请重新检查更新。',
    'cache_unavailable' => _cacheUnavailable,
    'rate_limited' => 'GitHub 请求受限，请稍后重试。',
    'source_proof_unavailable' => '无法验证当前安装，请从发行页手动更新。',
    'update_busy' || 'maintenance_active' => '正在执行另一项更新操作，请等待当前操作完成后再检查更新。',
    'gui_still_open' => '请先退出本安装的图形界面，再通过命令行重试更新。',
    'preparation_rejected' => '请先保存或取消未完成的编辑，再重试更新。',
    _ => installing ? '安装更新未完成，请重新打开应用，核对已安装版本。' : '下载更新未完成，请重试。',
  });
}
