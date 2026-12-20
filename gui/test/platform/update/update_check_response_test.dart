import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/platform/integration_failure.dart';
import 'package:sidravia_gui/platform/update/package_update_checker.dart';
import 'package:sidravia_gui/platform/update/update_check_response.dart';

void main() {
  const success =
      '{"schemaVersion":1,"ok":true,"code":"ok",'
      '"result":{"check":{"state":"available","candidate":'
      '{"version":"1.2.3","id":"2:22","notes":"Fix things","canApply":true}}}}';

  test('only a successful process can return a successful check', () {
    final result = decodeUpdateCheckResponse(0, success);
    expect(result.state, UpdateCheckState.available);
    expect(result.version, '1.2.3');
    expect(result.notes, 'Fix things');
    expect(result.installCandidateId, '2:22');
    expect(
      decodeUpdateCheckResponse(
        0,
        success.replaceFirst('"canApply":true', '"canApply":false'),
      ).installCandidateId,
      isNull,
    );
    expect(() => decodeUpdateCheckResponse(1, success), throwsFormatException);
  });

  test('a structured failure is reported safely with either exit code', () {
    const output =
        '{"schemaVersion":1,"ok":false,"code":"rate_limited",'
        '"message":"untrusted child output"}';
    for (final exitCode in [0, 1]) {
      expect(
        () => decodeUpdateCheckResponse(exitCode, output),
        throwsA(
          isA<IntegrationFailure>().having(
            (failure) => failure.message,
            'message',
            'GitHub 请求受限，请稍后重试。',
          ),
        ),
      );
    }
  });

  test('cache access failures guide checks, downloads and installs', () {
    const output =
        '{"schemaVersion":1,"ok":false,"code":"cache_unavailable",'
        '"message":"untrusted child output"}';
    final failure = throwsA(
      isA<IntegrationFailure>().having(
        (error) => error.message,
        'message',
        '更新缓存不可用，请检查缓存目录和权限。',
      ),
    );
    expect(() => decodeUpdateCheckResponse(1, output), failure);
    for (final installing in [true, false]) {
      expect(
        () => requireUpdateOperationResponse(1, output, installing: installing),
        failure,
      );
    }
  });

  test('maintenance blocks checks with a retry hint', () {
    const output =
        '{"schemaVersion":1,"ok":false,"code":"maintenance_active",'
        '"message":"untrusted child output"}';
    for (final exitCode in [0, 1]) {
      expect(
        () => decodeUpdateCheckResponse(exitCode, output),
        throwsA(
          isA<IntegrationFailure>().having(
            (failure) => failure.message,
            'message',
            '安装或更新正在进行，请稍后重试。',
          ),
        ),
      );
    }
  });

  test('only the matching download or handoff response confirms success', () {
    const download = '{"schemaVersion":1,"ok":true,"code":"ok"}';
    const handoff = '{"schemaVersion":1,"ok":true,"code":"handed_over"}';
    expect(
      () => requireUpdateOperationResponse(0, download, installing: false),
      returnsNormally,
    );
    expect(
      () => requireUpdateOperationResponse(0, handoff, installing: true),
      returnsNormally,
    );
    expect(
      () => requireUpdateOperationResponse(0, download, installing: true),
      throwsA(isA<IntegrationFailure>()),
    );
    expect(
      () => requireUpdateOperationResponse(0, handoff, installing: false),
      throwsA(isA<IntegrationFailure>()),
    );
  });

  test('a missing source proof directs users to a verified release', () {
    const output =
        '{"schemaVersion":1,"ok":false,'
        '"code":"source_proof_unavailable"}';
    expect(
      () => requireUpdateOperationResponse(1, output, installing: true),
      throwsA(
        isA<IntegrationFailure>().having(
          (failure) => failure.message,
          'message',
          '无法验证当前安装，请从发行页手动更新。',
        ),
      ),
    );
  });

  test('malformed responses and invalid release versions are rejected', () {
    for (final output in [
      'not json',
      '{"schemaVersion":2,"ok":false,"code":"rate_limited"}',
      '{"schemaVersion":1,"ok":false,"code":null}',
      success.replaceFirst('1.2.3', '../other'),
      success.replaceFirst('2:22', '--confirm'),
    ]) {
      expect(() => decodeUpdateCheckResponse(0, output), throwsFormatException);
    }
  });
}
