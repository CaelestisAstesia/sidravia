//go:build linux

package desktopowner

import (
	"context"
	"errors"

	"sidravia/internal/process/linuxproc"
)

type watcher struct {
	*linuxproc.Process
}

func Open(pid int, expected string) (Watcher, error) {
	process, err := linuxproc.ObserveGeneration(pid, expected)
	if process == nil {
		return nil, errors.Join(ErrIdentityUnavailable, err)
	}
	return &watcher{Process: process}, nil
}

// The lifecycle owner cancels and joins Wait before Close.
func (w *watcher) Wait(ctx context.Context) error {
	if ctx == nil {
		return context.Canceled
	}
	err := w.Process.Wait(ctx)
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return nil
	}
	return err
}
