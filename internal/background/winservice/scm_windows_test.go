package winservice

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	probePrefix       = "SidraviaSCMTest-"
	probeCleanupDelay = 600 * time.Millisecond
)

func TestNativeSCM(t *testing.T) {
	if os.Getenv("SIDRAVIA_TEST_TEMP_SCM") != "1" {
		t.Skip("requires an isolated Windows administrator runner")
	}
	manager, err := mgr.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Disconnect(); err != nil {
			t.Error(err)
		}
	})

	name := probePrefix + rand.Text()
	executable := copySCMProbe(t, name)
	service, err := manager.CreateService(name, executable, mgr.Config{
		StartType:        mgr.StartManual,
		ServiceStartName: "NT AUTHORITY\\LocalService",
	}, "-test.run=^TestSCMProbeProcess$", "--", name)
	if err != nil {
		if removeErr := os.RemoveAll(filepath.Dir(executable)); removeErr != nil {
			t.Errorf("remove probe directory: %v", removeErr)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanSCMProbe(t, manager, service, executable) })

	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	status, err := waitSCMState(service, svc.Running)
	if err != nil {
		t.Fatal(err)
	}
	if status.ProcessId == 0 || status.Accepts != svc.AcceptStop|svc.AcceptShutdown {
		t.Fatalf("unexpected ready service: %+v", status)
	}

	start := time.Now()
	if _, err := service.Control(svc.Stop); err != nil {
		t.Fatal(err)
	}
	status, err = waitSCMState(service, svc.Stopped)
	if err != nil {
		t.Fatal(err)
	}
	if status.Win32ExitCode != 0 || status.ServiceSpecificExitCode != 0 || time.Since(start) < probeCleanupDelay {
		t.Fatalf("SCM service exited without completing clean stop: %+v", status)
	}
}

func TestSCMProbeProcess(t *testing.T) {
	args := flag.Args()
	if len(args) != 1 || !strings.HasPrefix(args[0], probePrefix) {
		t.Skip("worker launched by SCM test only")
	}
	if err := Run(args[0], func(ctx context.Context, ready func()) error {
		user, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			return err
		}
		if !user.User.Sid.IsWellKnown(windows.WinLocalServiceSid) {
			return errors.New("unexpected probe service account")
		}
		var session uint32
		if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
			return err
		}
		if session != 0 {
			return errors.New("probe service is outside session 0")
		}
		ready()
		<-ctx.Done()
		time.Sleep(probeCleanupDelay)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func copySCMProbe(t *testing.T, name string) string {
	t.Helper()
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, name)
	dirPath, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Admins and SYSTEM own setup and cleanup. The worker can only read and execute.
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;0x1200A9;;;LS)")
	if err != nil {
		t.Fatal(err)
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err := windows.CreateDirectory(dirPath, &sa); err != nil {
		t.Fatal(err)
	}
	complete := false
	defer func() {
		if !complete {
			if err := os.RemoveAll(dir); err != nil {
				t.Errorf("remove incomplete probe directory: %v", err)
			}
		}
	}()

	srcPath, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	probe := filepath.Join(dir, "probe.exe")
	dst, err := os.OpenFile(probe, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(dst, src)
	if err := errors.Join(copyErr, dst.Close()); err != nil {
		t.Fatal(err)
	}
	complete = true
	return probe
}

func waitSCMState(service *mgr.Service, desired svc.State) (svc.Status, error) {
	deadline := time.Now().Add(20 * time.Second)
	for {
		status, err := service.Query()
		if err != nil || status.State == desired {
			return status, err
		}
		if status.State == svc.Stopped || time.Now().After(deadline) {
			return status, fmt.Errorf("waiting for SCM state %d: last status %+v", desired, status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func cleanSCMProbe(t *testing.T, manager *mgr.Mgr, service *mgr.Service, executable string) {
	t.Helper()
	defer func() {
		if service.Handle != 0 {
			if err := service.Close(); err != nil {
				t.Error(err)
			}
		}
	}()
	status, err := service.Query()
	if err != nil {
		t.Errorf("probe cleanup retained %s: %v", executable, err)
		return
	}
	if status.State == svc.StartPending {
		status, err = waitSCMState(service, svc.Running)
		if err != nil && status.State != svc.Stopped {
			t.Errorf("probe cleanup retained %s: %v", executable, err)
			return
		}
	}
	if status.State != svc.Stopped {
		if status.State != svc.StopPending {
			if _, err := service.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
				t.Errorf("probe cleanup retained %s: %v", executable, err)
				return
			}
		}
		if _, err := waitSCMState(service, svc.Stopped); err != nil {
			t.Errorf("probe cleanup retained %s: %v", executable, err)
			return
		}
	}
	if err := service.Delete(); err != nil {
		t.Errorf("delete probe service: %v", err)
		return
	}
	if err := service.Close(); err != nil {
		t.Errorf("close probe service: %v", err)
		return
	}
	service.Handle = 0
	deadline := time.Now().Add(5 * time.Second)
	for {
		existing, err := manager.OpenService(service.Name)
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			break
		}
		if err == nil {
			t.Errorf("probe service still registered: %v", existing.Close())
			return
		}
		if !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) || time.Now().After(deadline) {
			t.Errorf("probe service deletion unconfirmed: %v", err)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		err := os.RemoveAll(filepath.Dir(executable))
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("remove SCM probe directory: %v", err)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}
