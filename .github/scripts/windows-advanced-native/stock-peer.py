"""Start two copies of the tracked synthetic loopback peer for the stock GUI check."""
from contextlib import ExitStack
import json
from pathlib import Path
import socket
import sys
from types import SimpleNamespace
from unittest.mock import patch

import linux_desktop_fixture


class ObservedSocket(socket.socket):
    """Observe the existing fixture's own UDP send, without choosing responses."""

    def __init__(self, family, kind, evidence):
        super().__init__(family, kind)
        self.evidence = evidence
        self.logout_target = None
        self.ack_count = 0

    def recvfrom(self, size, flags=0):
        packet, address = super().recvfrom(size, flags)
        self.logout_target = address if len(packet) == 80 and packet[:2] == b"\x06\x01" else None
        return packet, address

    def sendto(self, response, address):
        sent = super().sendto(response, address)
        if address == self.logout_target and response[:1] == b"\x04":
            self.ack_count += 1
            receipt = self.evidence / "logout-ack.json"
            pending = receipt.with_suffix(".tmp")
            pending.write_text(json.dumps({
                "count": self.ack_count,
                "opcode": response[0],
                "size": len(response),
                "sent": sent,
                "localPort": self.getsockname()[1],
                "destinationPort": address[1],
            }), encoding="ascii")
            pending.replace(receipt)
        return sent


def main(directory):
    with ExitStack() as peers:
        ports = {}
        for case in ("first", "second"):
            target = directory / case
            target.mkdir()
            # Replace only this test fixture module's socket constructor.
            fixture_socket = SimpleNamespace(
                AF_INET=socket.AF_INET,
                SOCK_DGRAM=socket.SOCK_DGRAM,
                timeout=socket.timeout,
                socket=lambda family, kind: ObservedSocket(family, kind, target),
            )
            with patch.object(linux_desktop_fixture, "socket", fixture_socket):
                port, _, close = linux_desktop_fixture.business_peer(target)
            peers.callback(close)
            ports[case] = port
        (directory / "peer-ports.json").write_text(json.dumps(ports), encoding="ascii")
        if sys.stdin.readline().strip() != "stop":
            raise RuntimeError("loopback peer did not receive normal shutdown")


if __name__ == "__main__":
    main(Path(sys.argv[1]))
