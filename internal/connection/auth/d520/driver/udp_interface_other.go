//go:build !linux && !windows

package driver

import (
	"errors"
	"syscall"
)

func bindInterface(fd uintptr, id string) error { return errors.ErrUnsupported }

const addressInUse = syscall.EADDRINUSE
