//go:build windows

package endpoint

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"sidravia/internal/background/instancelock"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/transport"
)

func TestWindowsSingletonContentionIsTyped(t *testing.T) {
	token := windows.GetCurrentProcessToken()
	defer token.Close()
	user, e := token.GetTokenUser()
	if e != nil {
		t.Fatal(e)
	}
	ns, e := productlayout.NewNamespace(fmt.Sprintf("review-singleton-%d-%d", os.Getpid(), time.Now().UnixNano()))
	if e != nil {
		t.Fatal(e)
	}
	name, e := windows.UTF16PtrFromString(instancelock.RuntimeMutexName(user.User.Sid.String(), ns))
	if e != nil {
		t.Fatal(e)
	}
	held, e := windows.CreateMutex(nil, false, name)
	if e != nil {
		t.Fatal(e)
	}
	defer windows.CloseHandle(held)
	ready := false
	e = Run(context.Background(), Config{Namespace: ns, RuntimeInfoPath: t.TempDir() + "/unused-runtime.json", OnReady: func() { ready = true }})
	if ready {
		t.Fatal("nonowner signaled readiness")
	}
	if !errors.Is(e, ErrAlreadyRunning) {
		t.Fatalf("singleton contention=%v", e)
	}
}

func TestWindowsServiceListenFailureDoesNotPublishUserEndpoint(t *testing.T) {
	path := t.TempDir() + "/runtime.json"
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	err := Run(ctx, Config{
		WindowsService: true,
		// Missing build identity must fail before accessing machine registration.
		ProductVersion:  "1.0.0",
		RuntimeInfoPath: path,
		ServeLocal:      func(context.Context, transport.Connection) { t.Error("unexpected service client") },
		OnReady:         func() { t.Error("service signalled readiness without a listener") },
	})
	if FailureStage(err) != "ipc_listen" {
		t.Fatalf("Run: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("user runtime: %v", err)
	}
}
