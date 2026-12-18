package driver

import (
	"net"
	"net/netip"
	"testing"
)

type observedSocketEndpoints struct{ local, remote netip.AddrPort }
type socketRecordingObserver struct {
	*recordingObserver
	opened           []observedSocketEndpoints
	closed           []bool
	openingError     error
	openedAtRequests int
}

func (o *socketRecordingObserver) ProtocolSocketOpened(local, remote netip.AddrPort) error {
	o.opened = append(o.opened, observedSocketEndpoints{local, remote})
	if o.peer != nil {
		o.openedAtRequests = len(o.peer.requests())
	}
	return o.openingError
}
func (o *socketRecordingObserver) ProtocolSocketClosed(closed bool) {
	o.closed = append(o.closed, closed)
}

func assertSocketPortReleased(t *testing.T, endpoint netip.AddrPort) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(endpoint))
	if err != nil {
		t.Fatalf("owned socket port still occupied after Execute: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
}
