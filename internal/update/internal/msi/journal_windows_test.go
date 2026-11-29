//go:build windows

package msi

import (
	"context"
	"errors"
	"testing"
	"time"

	"sidravia/internal/installation/winmutex"
)

func TestMSIReceiptWaitDoesNotBlockApplicationStartup(t *testing.T) {
	unlock, err := lockMSIReceipt(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	// A second OS thread represents the desktop guard and another receipt
	// reader. Windows mutexes are recursive for the thread that owns them.
	started, read := make(chan error, 1), make(chan error, 1)
	go func() {
		release, err := winmutex.AcquireInstallation()
		if err == nil {
			release()
		}
		started <- err
		ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()
		release, err = lockMSIReceipt(ctx)
		if err == nil {
			release()
		}
		read <- err
	}()
	if err := <-started; err != nil {
		t.Fatalf("receipt lock blocked desktop startup: %v", err)
	}
	if err := <-read; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second receipt lock error = %v, want expired context", err)
	}
}
