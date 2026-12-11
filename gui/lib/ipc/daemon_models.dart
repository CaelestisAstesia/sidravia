part of 'ipc_models.dart';

const daemonModes = {'headless', 'desktop', 'systemd', 'windows_service'};

enum DaemonSessionMode { single, multi }

class DaemonStatus {
  const DaemonStatus({
    required this.productVersion,
    required this.buildId,
    required this.pid,
    required this.status,
    required this.mode,
    this.sessionMode = DaemonSessionMode.single,
    this.desktopOwnerPid,
    this.logLevel,
  });
  final String productVersion, buildId, status, mode;
  final DaemonSessionMode sessionMode;
  final int pid;
  final int? desktopOwnerPid;
  final String? logLevel;
}

class DaemonStopResult {
  const DaemonStopResult({required this.status});
  final String status;
}

DaemonStatus decodeDaemonStatus(String source) {
  final raw = decodeBindingCheckedJson(source);
  if (raw is! Map<String, dynamic>) throw const IpcProtocolException();
  final mode = _text(raw['mode']);
  final expected = mode == 'desktop'
      ? const {
          'productVersion',
          'buildId',
          'pid',
          'status',
          'mode',
          'desktopOwnerPid',
        }
      : const {'productVersion', 'buildId', 'pid', 'status', 'mode'};
  final value = decodeObjectValue(raw, {
    ...expected,
    if (raw.containsKey('sessionMode')) 'sessionMode',
    if (mode == 'desktop' && raw.containsKey('desktopOwnerStart'))
      'desktopOwnerStart',
    if (raw.containsKey("logLevel")) "logLevel",
  });
  if (value.containsKey('desktopOwnerStart')) {
    final start = value['desktopOwnerStart'];
    if (start is! String || !RegExp(r'^[1-9][0-9]*$').hasMatch(start)) {
      throw const IpcProtocolException();
    }
  }
  final sessionMode = switch (raw['sessionMode']) {
    null when !raw.containsKey('sessionMode') => DaemonSessionMode.single,
    'single' => DaemonSessionMode.single,
    'multi' => DaemonSessionMode.multi,
    _ => throw const IpcProtocolException(),
  };
  final logLevel = raw["logLevel"];
  if (logLevel != null &&
      !const {"info", "debug", "trace"}.contains(logLevel)) {
    throw const IpcProtocolException();
  }
  if (!daemonModes.contains(mode)) throw const IpcProtocolException();
  return DaemonStatus(
    sessionMode: sessionMode,
    logLevel: logLevel as String?,
    productVersion: _text(value['productVersion']),
    buildId: _text(value['buildId']),
    pid: _positive(value['pid']),
    status: _text(value['status']),
    mode: mode,
    desktopOwnerPid: mode == 'desktop'
        ? _positive(value['desktopOwnerPid'])
        : null,
  );
}

DaemonStopResult decodeDaemonStop(String source) {
  final value = decodeObject(source, const {'status'});
  final status = _text(value['status']);
  if (status != 'stopping') throw const IpcProtocolException();
  return DaemonStopResult(status: status);
}

class DaemonIssues {
  const DaemonIssues(
    this.revision,
    this.autoLoginConflict, {
    this.startupCredentialCode,
  });
  final BigInt revision;
  final List<String> autoLoginConflict;
  final String? startupCredentialCode;
}

DaemonIssues decodeDaemonIssues(String source) => decodeDaemonIssuesValue(
  decodeBindingCheckedJson(source, preserveUnsignedRevision: true),
);

final _configurationIdPattern = RegExp(
  r'^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$',
);

DaemonIssues decodeDaemonIssuesValue(Object? raw) {
  final value = decodeObjectValue(raw, {'revision', 'issues'});
  final revision = value['revision'];
  if (revision is! BigInt) throw const IpcProtocolException();
  var ids = const <String>[];
  String? startupCredentialCode;
  for (final entry in _list(value['issues'])) {
    final issue = decodeObjectValue(entry, {'code', 'configurationIds'});
    final code = _text(issue['code']);
    switch (code) {
      case 'configuration_auto_login_conflict':
        final members = _list(issue['configurationIds']).map(_text).toList();
        if (ids.isNotEmpty ||
            members.length < 2 ||
            members.any((id) => !_configurationIdPattern.hasMatch(id)) ||
            members.toSet().length != members.length) {
          throw const IpcProtocolException();
        }
        ids = List.unmodifiable(members);
      case 'credential_missing' ||
          'credential_locked' ||
          'credential_store_unavailable' ||
          'credential_store_no_provider' ||
          'credential_store_timeout' ||
          'credential_store_unsupported' ||
          'credential_helper_failure' ||
          'credential_insecure_transport' ||
          'credential_store_failure':
        final member = _list(issue['configurationIds']);
        if (startupCredentialCode != null ||
            member.length != 1 ||
            !_configurationIdPattern.hasMatch(_text(member.single))) {
          throw const IpcProtocolException();
        }
        startupCredentialCode = code;
    }
  }
  return DaemonIssues(
    revision,
    ids,
    startupCredentialCode: startupCredentialCode,
  );
}
