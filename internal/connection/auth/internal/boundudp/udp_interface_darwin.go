package boundudp

import (
	"net"

	"golang.org/x/sys/unix"
)

func bindInterface(fd uintptr, id string) error {
	iface, err := net.InterfaceByName(id)
	if err != nil {
		return err
	}
	return unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, iface.Index)
}

const AddressInUse = unix.EADDRINUSE
