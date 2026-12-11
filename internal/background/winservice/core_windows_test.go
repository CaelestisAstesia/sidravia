package winservice

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"sidravia/internal/daemon"
	productlayout "sidravia/internal/installation/layout"
)

func TestNativeSCMCore(t *testing.T) {
	if os.Getenv("SIDRAVIA_TEST_TEMP_SCM") != "1" {
		t.Skip("requires an isolated Windows administrator runner")
	}
	core := os.Getenv("SIDRAVIA_TEST_SCM_CORE")
	if !filepath.IsAbs(core) {
		t.Fatal("an absolute path to the candidate sidraviad executable is required")
	}

	var err error
	manager := connectSCMProbe(t)
	name := probePrefix + rand.Text()
	dir := createSCMProbePath(t, name)
	registered := false
	t.Cleanup(func() { cleanUnregisteredSCMProbe(t, dir, registered) })

	executable := filepath.Join(dir, "sidraviad.exe")
	startArgs := []string{"--windows-service", name}
	diagnosticPath := ""
	if os.Getenv("SIDRAVIA_SCM_DIAGNOSTIC") == "1" {
		core, err = os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		createSCMTestDirectory(t, filepath.Join(dir, "diagnostic"), "D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;FA;;;LS)")
		diagnosticPath = filepath.Join(dir, "diagnostic", "startup.log")
		startArgs = []string{"-test.run=^TestSCMCoreDiagnosticProcess$", "--", name, diagnosticPath}
		defer func() {
			if data, err := os.ReadFile(diagnosticPath); err == nil {
				t.Logf("isolated startup diagnostic: %s", data)
			} else {
				t.Logf("read isolated startup diagnostic: %v", err)
			}
		}()
	}
	copySCMProbeFile(t, core, executable)
	if err := os.WriteFile(filepath.Join(dir, productlayout.DescriptionName), []byte(productlayout.PortableCoreDescription), 0o600); err != nil {
		t.Fatal(err)
	}
	profiles := filepath.Join(dir, "institution-profiles")
	if err := os.Mkdir(profiles, 0o700); err != nil {
		t.Fatal(err)
	}
	copySCMProbeFile(t, "../../daemon/testdata/runtime-jlu-profile.json", filepath.Join(profiles, "jlu.json"))
	// Allow the worker to publish runtime information while keeping its executable
	// and call inputs under the administrator's control.
	createSCMTestDirectory(t, filepath.Join(dir, "runtime"), "D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;FA;;;LS)")

	service := registerSCMProbe(t, manager, name, executable, startArgs...)
	registered = true
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	status, err := waitSCMState(service, svc.Running)
	if err != nil {
		t.Fatal(err)
	}
	pid := status.ProcessId
	process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	var session uint32
	if err := windows.ProcessIdToSessionId(pid, &session); err != nil || session != 0 {
		t.Fatalf("SCM Core session = %d, error = %v, want session 0", session, err)
	}
	isLocalService, err := isLocalServiceProcess(process)
	if err != nil {
		t.Fatal(err)
	}
	if !isLocalService {
		t.Fatal("SCM Core does not run as non-elevated LocalService")
	}
	assertCoreListener(t, pid)

	if _, err := service.Control(svc.Stop); err != nil {
		t.Fatal(err)
	}
	status, err = waitSCMState(service, svc.Stopped)
	if err != nil {
		t.Fatal(err)
	}
	if status.Win32ExitCode != 0 || status.ServiceSpecificExitCode != 0 {
		t.Fatalf("SCM Core stopped with error: %+v", status)
	}
	waited, err := windows.WaitForSingleObject(process, 5_000)
	if err != nil || waited != windows.WAIT_OBJECT_0 {
		t.Fatalf("process exit: wait status=%d error=%v", waited, err)
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(process, &exitCode); err != nil || exitCode != 0 {
		t.Fatalf("Core exit code=%d error=%v", exitCode, err)
	}
}

func isLocalServiceProcess(process windows.Handle) (bool, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return false, err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return false, err
	}
	return !token.IsElevated() && user.User.Sid.IsWellKnown(windows.WinLocalServiceSid), nil
}

func assertCoreListener(t *testing.T, pid uint32) {
	t.Helper()
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, filepath.Join(systemDir, "netstat.exe"), "-ano", "-p", "tcp").Output()
	if err != nil {
		t.Fatal(err)
	}
	pidColumn := strconv.FormatUint(uint64(pid), 10)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 5 && fields[0] == "TCP" && strings.HasPrefix(fields[1], "127.0.0.1:") &&
			fields[2] == "0.0.0.0:0" && fields[4] == pidColumn {
			return
		}
	}
	t.Fatalf("SCM Core PID %d has no listening loopback endpoint", pid)
}

func TestSCMCoreDiagnosticProcess(t *testing.T) {
	args := flag.Args()
	if len(args) != 2 || !strings.HasPrefix(args[0], probePrefix) {
		t.Skip("isolated service diagnostic worker")
	}
	if err := Run(args[0], func(ctx context.Context, ready func()) error {
		logfile, err := os.Create(args[1])
		if err != nil {
			return err
		}
		defer logfile.Close()
		fmt.Fprintf(logfile, "elevated=%v\n", windows.GetCurrentProcessToken().IsElevated())
		os.Stderr = logfile
		if code := daemon.RunManaged(ctx, "0.8.0-test", "diagnostic", ready); code != 0 {
			return fmt.Errorf("diagnostic Core exit %d", code)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
