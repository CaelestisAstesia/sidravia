package boundudp

import (
	"context"
	"net"
	"net/netip"
	"syscall"
)

func Dial(ctx context.Context, interfaceID string, clientIPv4 [4]byte, localPortNum int, serverAddr netip.Addr, serverPort uint16) (*net.UDPConn, error) {
	localAddr := &net.UDPAddr{IP: append(net.IP(nil), clientIPv4[:]...), Port: localPortNum}
	remoteAddr := net.UDPAddrFromAddrPort(netip.AddrPortFrom(serverAddr, serverPort))
	dialer := net.Dialer{LocalAddr: localAddr}
	if interfaceID != "" {
		dialer.Control = func(_, _ string, socket syscall.RawConn) error {
			var bindErr error
			if err := socket.Control(func(fd uintptr) { bindErr = bindInterface(fd, interfaceID) }); err != nil {
				return err
			}
			return bindErr
		}
	}
	conn, err := dialer.DialContext(ctx, "udp4", remoteAddr.String())
	if err != nil {
		return nil, err
	}
	return conn.(*net.UDPConn), nil
}
