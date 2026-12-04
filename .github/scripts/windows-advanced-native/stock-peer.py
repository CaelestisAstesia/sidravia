"""Start two copies of the tracked synthetic loopback peer for the stock GUI check."""
from contextlib import ExitStack
import json
from pathlib import Path
import sys

from linux_desktop_fixture import business_peer


def main(directory):
    with ExitStack() as peers:
        ports = {}
        for case in ("first", "second"):
            target = directory / case
            target.mkdir()
            port, _, close = business_peer(target)
            peers.callback(close)
            ports[case] = port
        (directory / "peer-ports.json").write_text(json.dumps(ports), encoding="ascii")
        if sys.stdin.readline().strip() != "stop":
            raise RuntimeError("loopback peer did not receive normal shutdown")


if __name__ == "__main__":
    main(Path(sys.argv[1]))
