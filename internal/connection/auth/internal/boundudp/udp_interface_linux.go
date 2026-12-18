package boundudp

import "golang.org/x/sys/unix"

func bindInterface(fd uintptr, id string) error { return unix.BindToDevice(int(fd), id) }

const AddressInUse = unix.EADDRINUSE
