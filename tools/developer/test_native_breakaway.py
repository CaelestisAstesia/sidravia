"""Harmless ordinary-user probe for explicit Windows native update acceptance."""
import json
import os
from pathlib import Path
import subprocess
import sys

from windows_identity import identity


def main():
    if os.name != 'nt':
        raise RuntimeError('Windows probe only')
    current = identity()
    if '--child' in sys.argv:
        print(json.dumps(current))
        return
    if not current['in_job'] or ('--expect-blocked' not in sys.argv and current['integrity'] != 8192):
        raise RuntimeError('expected contained, non-elevated ordinary-user stage')
    try:
        result = subprocess.run([sys.executable, __file__, '--child'], creationflags=0x01000000,
                                capture_output=True, text=True, timeout=15, check=True)
    except OSError as error:
        if '--expect-blocked' not in sys.argv or error.winerror != 5:
            raise
        print(json.dumps(dict(parent=current, breakaway='blocked_as_expected')))
        return
    if '--expect-blocked' in sys.argv:
        raise RuntimeError('default runner unexpectedly allowed breakaway')
    child = json.loads(result.stdout)
    print(json.dumps(dict(parent=current, child=child)), flush=True)
    if len(current['owned_jobs']) != 2 or not all(current['owned_jobs'].values()) or any(child['owned_jobs'].values()) or any(child[k] != current[k] for k in ('sid', 'integrity', 'session')):
        raise RuntimeError('breakaway changed user/session/integrity or remained contained')
    print(json.dumps(dict(parent=current, child=child, breakaway='explicitly_allowed')))
    if '--leak-probe' in sys.argv:
        root = Path(os.environ['SIDRAVIA_NATIVE_FIXTURE_ROOT'])
        if not (root / '.sidravia-native-owner').is_file():
            raise RuntimeError('owned native fixture root required')
        source = root / 'cleanup_sentinel.go'
        source.write_text('package main\nimport "time"\nfunc main(){time.Sleep(5*time.Minute)}\n')
        executable = root / 'cleanup_sentinel.exe'
        subprocess.run(['go', 'build', '-o', str(executable), str(source)], check=True, timeout=90)
        process = subprocess.Popen([str(executable)], creationflags=0x01000000,
                                   stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        print(json.dumps(dict(expected_cleanup_failure=True, escaped_pid=process.pid, executable=str(executable))), flush=True)


if __name__ == '__main__':
    main()
