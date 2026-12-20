package daemonctl

import (
	"errors"

	"golang.org/x/sys/windows"
)

func connectionRefused(err error) bool {
	return errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED)
}
