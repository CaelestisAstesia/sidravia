"""Require the installed machine layout subtest even when go test exits zero."""
from pathlib import Path
import subprocess
import sys

from windows_go_receipt import verify_events


PACKAGE = 'sidravia/internal/installation/layout'
PARENT = 'TestInstalledMSIScope'
MACHINE = 'SIDRAVIA_TEST_MACHINE_MSI_DIR'


def verify(events):
    verify_events(events, PACKAGE, {PARENT: (), f'{PARENT}/{MACHINE}': ()})


if __name__ == '__main__':
    run = subprocess.run(['go', 'test', '-json', '-count=1', '-run', f'^{PARENT}$/^{MACHINE}$',
                          './internal/installation/layout'], stdout=subprocess.PIPE, timeout=180)
    Path('service-receipt/layout.jsonl').write_bytes(run.stdout)
    sys.stdout.buffer.write(run.stdout)
    run.check_returncode()
    verify(run.stdout)
