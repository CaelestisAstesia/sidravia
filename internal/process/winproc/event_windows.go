//go:build windows

package winproc

import (
	"context"
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

var ErrEventOwnerExited = errors.New("process exited before handoff")

// WaitForEventOrExit observes an event and the exact child process together.
// When both are signaled, the child's exit takes precedence.
func WaitForEventOrExit(ctx context.Context, event windows.Handle, owner *os.Process) error {
	var result error
	handleErr := owner.WithHandle(func(handle uintptr) {
		handles := []windows.Handle{windows.Handle(handle), event}
		for ctx.Err() == nil {
			status, err := windows.WaitForMultipleObjects(handles, false, 100)
			if err != nil {
				result = err
				return
			}
			switch status {
			case windows.WAIT_OBJECT_0:
				result = ErrEventOwnerExited
				return
			case windows.WAIT_OBJECT_0 + 1:
				result = ctx.Err()
				return
			case uint32(windows.WAIT_TIMEOUT):
				continue
			default:
				result = fmt.Errorf("unexpected handoff wait result: %d", status)
				return
			}
		}
		result = ctx.Err()
	})
	return errors.Join(handleErr, result)
}
