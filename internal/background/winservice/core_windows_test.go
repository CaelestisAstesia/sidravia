package winservice

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	// Give the workload its normal writable directories so a missing data
	// directory cannot stand in for refusal of an unauthorized identity.
	for _, subdir := range []string{"config", "runtime"} {
		createSCMTestDirectory(t, filepath.Join(dir, subdir), "D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;FA;;;LS)")
	}

	service := registerSCMProbe(t, manager, name, daemon, "--windows-service", name)
	registered = true
	config, err := service.Config()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(config.ServiceStartName, `NT AUTHORITY\LocalService`) {
		t.Fatal("expected the unprovisioned LocalService identity")
	}
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	// Waiting for Running makes a successful start fail the test immediately.
	// The dispatcher reports workload failure with a service-specific code;
	// an SCM logon failure, missing executable or process crash is not enough.
	status, err := waitSCMState(service, svc.Running)
	if err == nil || status.State != svc.Stopped ||
		status.Win32ExitCode != uint32(windows.ERROR_SERVICE_SPECIFIC_ERROR) ||
		status.ServiceSpecificExitCode != serviceFailureExitCode {
		t.Fatalf("expected LocalService workload refusal before readiness: %+v / %v", status, err)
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
