//go:build !linux && !windows

package boundudp

import (
	"errors"
	"syscall"
)

func bindInterface(fd uintptr, id string) error { return errors.ErrUnsupported }

const AddressInUse = syscall.EADDRINUSE
