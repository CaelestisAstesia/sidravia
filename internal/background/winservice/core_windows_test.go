package winservice

import (
	"context"
	"crypto/rand"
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

	manager := connectSCMProbe(t)
	name := probePrefix + rand.Text()
	dir := createSCMProbePath(t, name)
	registered := false
	t.Cleanup(func() { cleanUnregisteredSCMProbe(t, dir, registered) })

	daemon := filepath.Join(dir, "sidraviad.exe")
	copySCMProbeFile(t, core, daemon)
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
	for _, subdir := range []string{"config", "runtime"} {
		createSCMTestDirectory(t, filepath.Join(dir, subdir), "D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;FA;;;LS)")
	}

	service := registerSCMProbe(t, manager, name, daemon, "--windows-service", name)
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
	if err := waitProbeProcessExit(process); err != nil {
		t.Fatal(err)
	}
}

func waitProbeProcessExit(process windows.Handle) error {
	waited, err := windows.WaitForSingleObject(process, 5_000)
	if err != nil || waited != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("process exit: wait status=%d error=%v", waited, err)
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(process, &exitCode); err != nil || exitCode != 0 {
		return fmt.Errorf("probe exit code=%d error=%v", exitCode, err)
	}
	return nil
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
	return user.User.Sid.IsWellKnown(windows.WinLocalServiceSid), nil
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
