import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/platform/installation/manager_process.dart';
import 'package:sidravia_gui/platform/integration_failure.dart';

const _python = '/usr/bin/python3';
const _deadline = Duration(seconds: 5);

Matcher _failure(String message) => throwsA(
  isA<IntegrationFailure>().having(
    (error) => error.message,
    'message',
    message,
  ),
);

void main() {
  test(
    'returns the original exit code and keeps diagnostic output private',
    () async {
      final manager = ManagerProcess();
      addTearDown(manager.close);
      final result = await manager.run(_python, [
        '-c',
        'import sys; print("receipt"); print("private", file=sys.stderr); sys.exit(7)',
      ], timeout: _deadline);
      expect(result, (code: 7, output: 'receipt\n'));
    },
    skip: !Platform.isLinux,
  );

  for (final descriptor in [1, 2]) {
    test('limits bytes on descriptor $descriptor', () async {
      final manager = ManagerProcess();
      addTearDown(manager.close);
      await expectLater(
        manager.run(_python, [
          '-c',
          'import os; os.write($descriptor, b"x" * 65537)',
        ], timeout: _deadline),
        _failure('维护工具返回了过大的结果。'),
      );
    }, skip: !Platform.isLinux);
  }

  test('times out and reaps a child that ignores termination', () async {
    final manager = ManagerProcess();
    addTearDown(manager.close);
    final elapsed = Stopwatch()..start();
    await expectLater(
      manager.run(
        _python,
        [
          '-c',
          'import signal; signal.signal(signal.SIGTERM, signal.SIG_IGN); signal.pause()',
        ],
        timeout: const Duration(milliseconds: 500),
        terminationGrace: const Duration(milliseconds: 100),
      ),
      _failure('维护操作超时，请刷新状态。'),
    );
    expect(elapsed.elapsed, lessThan(_deadline));
  }, skip: !Platform.isLinux);

  test('close sends termination and waits for its recovery work', () async {
    final manager = ManagerProcess();
    final directory = await Directory.systemTemp.createTemp(
      'sidravia-manager-',
    );
    final ready = File('${directory.path}/ready');
    final restored = File('${directory.path}/restored');
    addTearDown(() async {
      await manager.close();
      await directory.delete(recursive: true);
    });
    final pending = expectLater(
      manager.run(
        _python,
        [
          '-c',
          r'''
import pathlib, signal, sys, time
def restore(*_):
    time.sleep(0.2)
    pathlib.Path(sys.argv[2]).touch()
    sys.exit(1)
signal.signal(signal.SIGTERM, restore)
pathlib.Path(sys.argv[1]).touch()
signal.pause()
''',
          ready.path,
          restored.path,
        ],
        timeout: _deadline,
        terminationGrace: const Duration(seconds: 2),
      ),
      _failure('维护操作已取消。'),
    );
    final startup = Stopwatch()..start();
    while (!await ready.exists()) {
      expect(startup.elapsed, lessThan(_deadline));
      await Future<void>.delayed(const Duration(milliseconds: 15));
    }
    await manager.close().timeout(_deadline);
    await pending;
    expect(await restored.exists(), isTrue);
    await expectLater(
      manager.run(_python, const ['-V'], timeout: _deadline),
      _failure('维护操作已取消。'),
    );
  }, skip: !Platform.isLinux);
}
