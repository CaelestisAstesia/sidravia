"""Fixed identities for the isolated machine upgrade trial, never release inputs."""
from pathlib import Path
import sys

REPO = Path(__file__).resolve().parents[3]
CODES = {'a': '{E624FA0B-CB26-5112-83BD-2279B570F3F2}', 'b': '{12074DE4-B8D3-55F5-AD9E-5FF4E2881EA0}'}
VERSIONS = {'a': '0.8.1', 'b': '0.8.2'}

# The sibling scripts use unqualified imports. Load them together before our
# identically named entry points can shadow them.
sys.path.insert(0, str(REPO / 'tools/probes/windows-msi-rollback'))
try:
    import prepare as injection
    import probe as rollback
finally:
    sys.path.pop(0)

digest = injection.digest
