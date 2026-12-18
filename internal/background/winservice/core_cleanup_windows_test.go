package winservice

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// The real Core protects these folders for its service account and SYSTEM.
// Use the same account to remove known-empty folders once Core has stopped
// and its service registration is gone.
func cleanSCMDataAsOwner(t *testing.T, manager *mgr.Mgr, dir string) (removed bool) {
	t.Helper()
	if !strings.HasPrefix(filepath.Base(dir), probePrefix) {
		t.Error("refusing to clean a directory outside the SCM fixture")
		return false
	}
	src, err := os.Executable()
	if err != nil {
		t.Error(err)
		return false
	}
	cleaner := filepath.Join(dir, "cleanup.exe")
	copySCMProbeFile(t, src, cleaner)
	name := probePrefix + rand.Text()
	service, err := createSCMProbeService(manager, name, cleaner, "-test.run=^TestSCMCoreCleanupProcess$", "--", name)
	if err != nil {
		t.Errorf("setup the LocalService cleanup fixture: %v", err)
		return false
	}
	defer func() {
		removed = unregisterSCMProbe(t, manager, service, cleaner) && removed
	}()
	if err := service.Start(); err != nil {
		t.Errorf("start the LocalService cleanup fixture: %v", err)
		return false
	}
	running, err := waitSCMState(service, svc.Running)
	if err != nil {
		t.Errorf("verify owner removed its empty data directories: %v", err)
		return false
	}
	process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, running.ProcessId)
	if err != nil {
		t.Errorf("hold LocalService cleanup process identity: %v", err)
		return false
	}
	defer windows.CloseHandle(process)
	if _, err := service.Control(svc.Stop); err != nil {
		t.Errorf("stop the LocalService cleanup fixture: %v", err)
		return false
	}
	status, err := waitSCMState(service, svc.Stopped)
	if err != nil || status.Win32ExitCode != 0 || status.ServiceSpecificExitCode != 0 {
		t.Errorf("verify LocalService cleanup exit: %+v / %v", status, err)
		return false
	}
	if err := waitProbeProcessExit(process); err != nil {
		t.Error(err)
		return false
	}
	for _, subdir := range []string{"config", "runtime"} {
		if _, err := os.Lstat(filepath.Join(dir, subdir)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("SCM data directory %s removal was not confirmed: %v", subdir, err)
			return false
		}
	}
	return true
}

func TestSCMCoreCleanupProcess(t *testing.T) {
	args := flag.Args()
	if len(args) != 1 || !strings.HasPrefix(args[0], probePrefix) {
		t.Skip("fixture worker only")
	}
	if err := Run(args[0], func(ctx context.Context, ready func()) error {
		user, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil || !user.User.Sid.IsWellKnown(windows.WinLocalServiceSid) {
			return errors.New("unexpected Windows fixture cleanup identity")
		}
		actualExe, err := os.Executable()
		if err != nil {
			return err
		}
		dir := filepath.Dir(actualExe)
		if !strings.HasPrefix(filepath.Base(dir), probePrefix) {
			return errors.New("unexpected Windows fixture directory")
		}
		for _, subdir := range []string{"config", "runtime"} {
			path := filepath.Join(dir, subdir)
			items, err := os.ReadDir(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if len(items) != 0 {
				return fmt.Errorf("temporary SCM folder %s is not empty", subdir)
			}
			if err := os.Remove(path); err != nil {
				return err
			}
		}
		ready()
		<-ctx.Done()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
