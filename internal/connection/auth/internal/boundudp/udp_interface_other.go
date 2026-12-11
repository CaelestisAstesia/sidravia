//go:build !linux && !windows && !darwin

package boundudp

import (
	"errors"
	"syscall"
)

func bindInterface(fd uintptr, id string) error { return errors.ErrUnsupported }

const AddressInUse = syscall.EADDRINUSE
