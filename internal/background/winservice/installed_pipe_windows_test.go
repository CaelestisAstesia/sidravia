//go:build sidravia_scm_pipe_probe

package winservice

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"sidravia/internal/background/management/servicecommand"
	"sidravia/internal/installation/msi"
	"sidravia/internal/installation/userservice"
	"sidravia/internal/ipc/client"
	"sidravia/internal/ipc/contract"
	"sidravia/internal/ipc/transport"
)

func TestInstalledPipe(t *testing.T)  { exerciseInstalled(t, false) }
func TestInstalledSetup(t *testing.T) { exerciseInstalled(t, true) }

func exerciseInstalled(t *testing.T, setupOnly bool) {
	root, build := os.Getenv("SIDRAVIA_TEST_MACHINE_MSI_DIR"), os.Getenv("GITHUB_SHA")
	if os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || root == "" || len(build) != 40 {
		t.Skip("requires an isolated hosted machine MSI installation")
	}
	if _, err := hex.DecodeString(build); err != nil || !filepath.IsAbs(root) {
		t.Fatal("invalid fixture identity")
	}
	const version = "0.8.0-alpha.1"
	service, err := connectSCMProbe(t).OpenService(serviceName)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := service.Close(); err != nil {
			t.Error(err)
		}
	})
	cfg, err := service.Config()
	expected := `"` + filepath.Join(root, "sidraviad.exe") + `" --windows-service Sidravia`
	if err != nil || cfg.BinaryPathName != expected || cfg.ServiceStartName != `NT SERVICE\Sidravia` || cfg.StartType != mgr.StartManual {
		t.Fatalf("unexpected installed service: %v", err)
	}
	if status, err := service.Query(); err != nil || status.State != svc.Stopped {
		t.Fatalf("fixture must start stopped: %v / %v", status, err)
	}
	controller, err := NewInstalledController(filepath.Join(root, "sidraviad.exe"))
	if err != nil {
		t.Fatal(err)
	}
	sid, err := serviceIdentity()
	if err != nil {
		t.Fatal(err)
	}
	approved, err := ElevatedOperatorSID()
	if err != nil {
		t.Fatalf("approving administrator: %v", err)
	}
	operator, other := scmProbeAccount{sid: approved}, newSCMProbeAccount(t)
	const code = "{C4EF4D91-3E7A-5D42-A8E8-0C5077A74CA6}"
	exe := filepath.Join(root, "sidraviad.exe")
	if err := GrantOperator("{00000000-0000-0000-0000-000000000000}", exe, operator.sid); !errors.Is(err, msi.ErrMachineOwnerMismatch) {
		t.Fatalf("wrong product granted control: unexpected result %v", err)
	}
	changeViaManager(t, root, "grant", operator.sid, code, exe)
	granted := true
	t.Cleanup(func() {
		if granted {
			if err := RevokeOperator(code, exe, operator.sid); err != nil {
				t.Errorf("revoke in cleanup: %v", err)
			}
		}
	})
	if err := GrantOperator(code, exe, other.sid); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("operator replaced without prior revocation: unexpected result %v", err)
	}
	if err := RevokeOperator(code, exe, other.sid); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("wrong SID removed registration: unexpected result %v", err)
	}
	t.Cleanup(func() {
		status, err := service.Query()
		if err == nil && status.State == svc.StartPending {
			status, err = waitSCMState(service, svc.Running)
		}
		if err == nil && status.State == svc.Running {
			_, err = service.Control(svc.Stop)
		}
		if err == nil {
			_, err = waitSCMState(service, svc.Stopped)
		}
		if err != nil {
			t.Errorf("cleanup installed service: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 350*time.Second)
	defer cancel()
	t.Log("elevated_manager_grant_checked=true unrelated_sid_rejected=true")
	if setupOnly {
		// Keep setup/profile evidence separate. This must never satisfy the UAC check.
		status, submitted, err := controller.Start(ctx)
		if err != nil || !submitted || status.State != StateRunning || status.PID == 0 {
			t.Fatalf("setup profile startup: %+v submitted=%v err=%v", status, submitted, err)
		}
		conn, peer, err := DialStream(ctx, build, version)
		if err != nil {
			t.Fatalf("setup profile pipe: %v", err)
		}
		if peer.PID != status.PID || peer.Generation == "" {
			conn.Close()
			t.Fatal("setup profile identity")

		}
		t.Log("elevated_profile_start=true elevated_pipe_identity=true")
		checkInstalledProfiles(t, ctx, client.NewConnected(transport.Stream(conn), build))
		runInstalledClients(t, other, 0, build, "denied")
		stopped, _, err := controller.Stop(ctx)
		if err != nil || stopped.State != StateStopped {
			t.Fatalf("setup stop: %+v err=%v", stopped, err)
		}
		checkRemovalBlocked(t, ctx)
		changeViaManager(t, root, "revoke", operator.sid, code, exe)
		granted = false
		t.Log("elevated_manager_revoke_checked=true unrelated_user_denied=true uninstall_guard_checked=true")
		return
	}
	process, err := windows.OpenCurrentProcessToken()
	if err != nil {
		t.Fatal(err)
	}
	defer process.Close()
	token, linkErr := process.GetLinkedToken()
	if linkErr != nil {
		t.Fatalf("host lacks linked UAC token: %v", linkErr)
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil || user.User.Sid.String() != approved || token.IsElevated() {
		t.Fatal("expected filtered token for approving administrator")
	}
	operator.token = token
	runAsSCMProbeAccount(t, operator, func() {})
	t.Log("operator_registered=true admin_self_confirmed=true filtered_token=true manager_grant=true wrong_product_rejected=true replacement_rejected=true")
	var pid uint32
	runAsSCMProbeAccount(t, operator, func() {
		status, submitted, err := controller.Start(ctx)
		if err != nil || !submitted || status.State != StateRunning || status.PID == 0 {
			t.Fatalf("ordinary start: %+v submitted=%v err=%v", status, submitted, err)
		}
		pid = status.PID
		t.Logf("ordinary_start=true pid=%d", pid)
	})
	if err := msi.CheckMachineService(code, exe, true); !errors.Is(err, msi.ErrMachineServiceActive) {
		t.Fatalf("live removal: %v", err)
	}
	if err := RevokeOperator(code, exe, operator.sid); !errors.Is(err, msi.ErrMachineServiceActive) {
		t.Fatalf("revoked live service: unexpected result %v", err)
	}
	runAsSCMProbeAccount(t, other, func() {
		if _, err := controller.Status(ctx); !errors.Is(err, ErrAccessDenied) {
			t.Fatalf("second user SCM query: %v", err)
		}
		conn, _, err := DialStream(ctx, build, version)
		if conn != nil {
			conn.Close()
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, ErrAccessDenied) {
			t.Fatalf("second user Dial: %v", err)
		}
		pipe, err := openServicePipe(ctx, serviceName, pid)
		if pipe != nil {
			pipe.Close()
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("second user direct pipe access: %v", err)
		}
		t.Log("other_user_denied=true")
	})
	runAsSCMProbeAccount(t, operator, func() {
		conn, peer, err := DialStream(ctx, build, version)
		if err != nil {
			t.Fatalf("ordinary Dial: %v", err)
		}
		if peer.PID != pid || peer.Generation == "" {
			conn.Close()
			t.Fatal("invalid service peer")
		}
		c := client.NewConnected(transport.Stream(conn), build)
		response, callErr := c.Call(ctx, contract.MethodDaemonStatus, json.RawMessage("{}"))
		if err := errors.Join(callErr, c.Close()); err != nil || !response.OK {
			t.Fatalf("daemon.status: ok=%v err=%v", response.OK, err)
		}
		var result contract.StatusResult
		if err := json.Unmarshal(response.Result, &result); err != nil {
			t.Fatal(err)
		}
		if result.PID != int(pid) || result.Mode != contract.DaemonModeWindowsService || result.BuildID != build || result.ProductVersion != version || result.Status != "running" {
			t.Fatalf("daemon.status mismatch: pid=%d mode=%q status=%q", result.PID, result.Mode, result.Status)
		}
		t.Logf("ordinary_dial=true daemon_status=true pid=%d mode=%s", result.PID, result.Mode)
	})
	published, err := openProtectedKey(runtimeKey, registry.QUERY_VALUE, sid)
	if err != nil {
		t.Fatal(err)
	}
	record, _, err := published.GetBinaryValue(publicationValue)
	if err = errors.Join(err, published.Close()); err != nil || len(record) == 0 {
		t.Fatalf("read live publication: %v", err)
	}
	runInstalledClients(t, operator, pid, build, "read")
	t.Logf("ordinary_ctl=true ordinary_aot=true pid=%d", pid)
	runAsSCMProbeAccount(t, operator, func() {
		stopped, submitted, err := controller.Stop(ctx)
		if err != nil || !submitted || stopped.State != StateStopped || stopped.Win32ExitCode != 0 || stopped.ServiceSpecificExitCode != 0 {
			t.Fatalf("ordinary stop: %+v submitted=%v err=%v", stopped, submitted, err)
		}
	})
	key, err := openProtectedKey(runtimeKey, registry.QUERY_VALUE, sid)
	if err != nil {
		t.Fatalf("runtime key after stop: %v", err)
	}
	_, _, err = key.GetBinaryValue(publicationValue)
	if closeErr := key.Close(); closeErr != nil {
		t.Error(closeErr)
	}
	if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		t.Fatalf("publication after stop: %v", err)
	}
	t.Log("ordinary_stop=true publication_removed=true")
	if err := msi.CheckMachineService(code, exe, true); !errors.Is(err, msi.ErrMachineRegistrationPresent) {
		t.Fatalf("provisioned removal: %v", err)
	}
	checkRemovalBlocked(t, ctx)
	if err := msi.CheckMachineService(code, exe, true); !errors.Is(err, msi.ErrMachineRegistrationPresent) {
		t.Fatalf("installation changed after blocked removal: %v", err)
	}
	t.Log("provisioned_removal_rejected=true transaction_recovery=true")
	runInstalledClients(t, operator, 0, build, "control")
	if after, err := service.Query(); err != nil || after.State != svc.Stopped {
		t.Fatalf("lifecycle final state: %+v / %v", after, err)
	}
	t.Log("verified_control=true config_write_denied=true ctl_lifecycle=true manager_lifecycle=true")
	runInstalledClients(t, other, 0, build, "denied")
	if after, err := service.Query(); err != nil || after.State != svc.Stopped {
		t.Fatalf("unauthorized action changed state: %+v / %v", after, err)
	}
	t.Log("unauthorized_control_denied=true")
	runAsSCMProbeAccount(t, operator, func() {
		if _, _, err := controller.Start(ctx); err != nil {
			t.Fatal(err)
		}
	})
	before, err := readPublication(sid)
	if err != nil {
		t.Fatal(err)
	}
	runInstalledClients(t, operator, before.PID, build, "gui")
	after, err := readPublication(sid)
	if err != nil || before.Generation == after.Generation {
		t.Fatalf("GUI did not replace generation: %v", err)
	}
	if status, e := service.Query(); e != nil || status.State != svc.Running || status.ProcessId != after.PID {
		t.Fatalf("service did not survive GUI exit: %+v %v", status, e)
	}
	t.Logf("gui_control=true gui_initial_pid=%d gui_final_pid=%d gui_stop_confirmed=true gui_service_survived=true", before.PID, after.PID)
	runAsSCMProbeAccount(t, operator, func() {
		if status, _, err := controller.Stop(ctx); err != nil || status.State != StateStopped {
			t.Fatalf("post GUI stop: %+v %v", status, err)
		}
	})
	// Reproduce a stale publication without killing a running service.
	stale, err := openProtectedKey(runtimeKey, registry.SET_VALUE, sid)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(stale.SetBinaryValue(publicationValue, record), stale.Close()); err != nil {
		t.Fatal(err)
	}
	changeViaManager(t, root, "revoke", operator.sid, code, exe)
	granted = false
	if key, err := registry.OpenKey(registry.LOCAL_MACHINE, serviceKey, registry.QUERY_VALUE|registry.WOW64_64KEY); !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		if err == nil {
			key.Close()
		}
		t.Fatalf("operator key after revoke: %v", err)
	}
	runAsSCMProbeAccount(t, operator, func() {
		scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseServiceHandle(scm)
		name, err := windows.UTF16PtrFromString(serviceName)
		if err != nil {
			t.Fatal(err)
		}
		for _, right := range []uint32{windows.SERVICE_START, windows.SERVICE_STOP} {
			h, err := windows.OpenService(scm, name, right)
			if err == nil {
				windows.CloseServiceHandle(h)
			}
			if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				t.Fatalf("revoked service right %#x: %v", right, err)
			}
		}
	})
	if err := GrantOperator(code, exe, operator.sid); err != nil {
		t.Fatalf("regrant after stale publication: %v", err)
	}
	granted = true
	if err := RevokeOperator(code, exe, operator.sid); err != nil {
		t.Fatalf("final revoke: %v", err)
	}
	granted = false
	t.Log("stale_publication_recovered=true regrant_revoked=true")
	t.Log("live_revoke_rejected=true operator_revoked=true manager_revoke=true former_control_denied=true")
}

func runInstalledClients(t *testing.T, account scmProbeAccount, pid uint32, build, mode string) {
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, probePrefix+rand.Text())
	createSCMTestDirectory(t, dir, fmt.Sprintf("D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;0x1200A9;;;%s)", account.sid))
	worker := filepath.Join(dir, "worker.exe")
	t.Cleanup(func() {
		if err := os.Remove(worker); err != nil {
			t.Error(err)
		}
		if err := os.Remove(dir); err != nil {
			t.Error(err)
		}
	})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copySCMProbeFile(t, exe, worker)
	app, err := windows.UTF16PtrFromString(worker)
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := windows.UTF16FromString(windows.ComposeCommandLine([]string{worker, "-test.run=^TestInstalledClientsWorker$", "--", account.sid, strconv.Itoa(int(pid)), build, mode}))
	if err != nil {
		t.Fatal(err)
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		t.Fatal(err)
	}
	var process windows.ProcessInformation
	startup := windows.StartupInfo{}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	const logonWithProfile = 1
	local, err := windows.UTF16PtrFromString(".")
	if err != nil {
		t.Fatal(err)
	}
	var ok uintptr
	if account.username == nil {
		ok, _, err = scmAccessAdvapi.NewProc("CreateProcessWithTokenW").Call(
			uintptr(account.token), 0, uintptr(unsafe.Pointer(app)), uintptr(unsafe.Pointer(&cmd[0])), windows.CREATE_NO_WINDOW|windows.CREATE_SUSPENDED,
			0, uintptr(unsafe.Pointer(cwd)), uintptr(unsafe.Pointer(&startup)), uintptr(unsafe.Pointer(&process)))
	} else {
		ok, _, err = scmAccessAdvapi.NewProc("CreateProcessWithLogonW").Call(
			uintptr(unsafe.Pointer(account.username)), uintptr(unsafe.Pointer(local)),
			uintptr(unsafe.Pointer(&account.password[0])), logonWithProfile,
			uintptr(unsafe.Pointer(app)), uintptr(unsafe.Pointer(&cmd[0])), windows.CREATE_NO_WINDOW|windows.CREATE_SUSPENDED,
			0, uintptr(unsafe.Pointer(cwd)), uintptr(unsafe.Pointer(&startup)), uintptr(unsafe.Pointer(&process)))
	}
	runtime.KeepAlive(cmd)
	runtime.KeepAlive(account)
	if ok == 0 {
		t.Fatalf("start ordinary read-only worker: %v", err)
	}
	defer windows.CloseHandle(process.Process)
	defer windows.CloseHandle(process.Thread)
	if err := windows.AssignProcessToJobObject(job, process.Process); err != nil {
		if killErr := windows.TerminateProcess(process.Process, 1); killErr != nil {
			t.Error(killErr)
		}
		if state, e := windows.WaitForSingleObject(process.Process, 5000); e != nil || state != windows.WAIT_OBJECT_0 {
			t.Error("suspended worker did not exit")
		}
		t.Fatal(err)
	}
	defer func() {
		if err := windows.TerminateJobObject(job, 1); err != nil {
			t.Error(err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			var ids struct {
				Assigned, Listed uint32
				PID              [32]uintptr
			}
			if err := windows.QueryInformationJobObject(job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&ids)), uint32(unsafe.Sizeof(ids)), nil); err != nil {
				t.Error(err)
				return
			}
			if ids.Assigned == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Error("client job did not drain")
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
	}()
	if _, err := windows.ResumeThread(process.Thread); err != nil {
		t.Fatal(err)
	}
	timeout := uint32(55_000)
	if mode == "gui" {
		timeout = 200_000
	}
	wait, err := windows.WaitForSingleObject(process.Process, timeout)
	if err != nil || wait != windows.WAIT_OBJECT_0 {

		t.Fatalf("wait for ordinary read-only worker: %d / %v", wait, err)
	}
	var exit uint32
	if err := windows.GetExitCodeProcess(process.Process, &exit); err != nil || exit != 42 {
		t.Fatalf("ordinary %s worker exited before result: %d / %v", mode, exit, err)
	}
}

func TestInstalledClientsWorker(t *testing.T) {
	args := flag.Args()
	if len(args) != 4 {
		t.Skip("requires isolated worker")
	}
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil || token.IsElevated() || user.User.Sid.String() != args[0] {
		os.Exit(10)
	}
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX64, 0)
	if err != nil {
		os.Exit(11)
	}
	root = filepath.Join(root, "Sidravia")
	if args[3] == "gui" {
		os.Exit(runGUIWorker(root, args[1]))
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	if args[3] == "control" || args[3] == "denied" {
		exerciseManagement(ctx, root, args[3] == "denied")
		os.Exit(42)
	}
	if args[3] != "read" {
		os.Exit(23)
	}
	cmd := exec.CommandContext(ctx, filepath.Join(root, "sidraviactl.exe"), "daemon", "status")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		os.Exit(12)
	}
	for i, want := range []string{"windows_service", "PID：" + args[1] + " | ", "构建：" + args[2] + " | ", "（running）", "版本：0.8.0-alpha.1 | "} {
		if !strings.Contains(string(out), want) {
			os.Exit(13 + i)
		}
	}
	gui := exec.CommandContext(ctx, filepath.Join(root, "service-client.exe"))
	gui.Dir = root
	out, err = gui.Output()
	if err != nil {
		os.Exit(20)
	}
	var status struct {
		PID                                   int
		Mode, Status, BuildID, ProductVersion string
	}
	if json.Unmarshal(out, &status) != nil {
		os.Exit(21)
	}
	if strconv.Itoa(status.PID) != args[1] || status.Mode != "windows_service" || status.BuildID != args[2] || status.Status != "running" || status.ProductVersion != "0.8.0-alpha.1" {
		os.Exit(22)
	}
	os.Exit(42)
}

// The test process is a non-elevated interactive logon. Compare every
// successful command with the actual service, independently of its JSON.
func exerciseManagement(ctx context.Context, root string, denied bool) {
	controller, err := NewInstalledController(filepath.Join(root, "sidraviad.exe"))
	if err != nil {
		os.Exit(30)
	}
	if !denied {
		scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
		if err != nil {
			os.Exit(31)
		}
		name, _ := windows.UTF16PtrFromString(serviceName)
		for _, access := range []uint32{windows.SERVICE_CHANGE_CONFIG, windows.WRITE_DAC, windows.DELETE} {
			h, err := windows.OpenService(scm, name, access)
			if err == nil {
				windows.CloseServiceHandle(h)
			}
			if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				os.Exit(32)
			}
		}
		windows.CloseServiceHandle(scm)
	}
	for i, step := range []struct {
		manager bool
		action  string
		running bool
	}{
		{false, "status", false}, {false, "start", true}, {true, "status", true}, {true, "stop", false},
		{true, "start", true}, {false, "status", true}, {false, "stop", false}, {true, "status", false},
	} {
		exe, args := "sidraviactl.exe", []string{"integration", "service", step.action}
		if step.manager {
			exe, args = "sidraviamanager.exe", args[1:]
		}
		cmd := exec.CommandContext(ctx, filepath.Join(root, exe), args...)
		cmd.Dir = root
		out, err := cmd.Output()
		base := 50 + 10*i
		var state userservice.ServiceState
		var result servicecommand.Response
		if step.manager {
			if json.Unmarshal(out, &result) != nil || result.Version != 1 {
				os.Exit(base + 1)
			}
			state = result.State
		} else if json.Unmarshal(out, &state) != nil {
			os.Exit(base + 2)
		}
		if denied {
			var failure *exec.ExitError
			if !errors.As(err, &failure) || !step.manager && !strings.Contains(string(failure.Stderr), "当前用户无权管理此后台服务") || state.Running || state.Registered || step.manager && (result.OK || result.Code != "service_access_denied") {
				os.Exit(base + 3)
			}
			continue
		}
		if err != nil {
			os.Exit(base + 4)
		}
		if !state.Supported || !state.Registered || !state.RegistrationKnown || !strings.EqualFold(state.Directory, root) || state.Running != step.running {
			os.Exit(base + 5)
		}
		actual, err := controller.Status(ctx)
		if err != nil || step.running && (actual.State != StateRunning || actual.PID == 0) || !step.running && actual.State != StateStopped {
			os.Exit(base + 6)
		}
		if step.manager && (!result.OK || result.Code != "ok" || result.DaemonPID != int(actual.PID)) {
			os.Exit(base + 7)
		}
	}
}

func checkRemovalBlocked(t *testing.T, ctx context.Context) {
	t.Helper()
	msiPath := filepath.Join(os.Getenv("GITHUB_WORKSPACE"), "fixtures", "machine.msi")
	data, err := os.ReadFile(msiPath)
	if err != nil || !filepath.IsAbs(msiPath) || fmt.Sprintf("%x", sha256.Sum256(data)) != os.Getenv("EXPECTED_MACHINE") {
		t.Fatal("candidate mismatch")
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "blocked.log")
	cmd := exec.CommandContext(ctx, filepath.Join(system, "msiexec.exe"), "/x", msiPath, "/qn", "/norestart", "/l*v", log)
	var failure *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &failure) || failure.ExitCode() != 1603 {
		t.Fatalf("expected rejected uninstall: %v", err)
	}
	contents, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	// Windows Installer writes ANSI or UTF-16 logs.
	contents = bytes.ReplaceAll(contents, []byte{0}, nil)
	if !bytes.Contains(contents, []byte("CheckServiceRemoval. Return value 3.")) {
		t.Fatal("missing installer refusal at service ownership preflight")
	}
}

func runGUIWorker(root, initial string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	temp, err := os.MkdirTemp("", "sidravia-ui-")
	if err != nil {
		return 151
	}
	defer os.Remove(temp)
	report := filepath.Join(temp, "status.json")
	defer os.Remove(report)
	defer os.Remove(report + ".stage")
	ui := exec.CommandContext(ctx, filepath.Join(root, "Sidravia.exe"))
	ui.Dir = root
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "SIDRAVIA_") {
			ui.Env = append(ui.Env, entry)
		}
	}
	ui.Env = append(ui.Env, "SIDRAVIA_TEST_MACHINE_SERVICE=1", "SIDRAVIA_TEST_SERVICE_REPORT="+report)
	ui.WaitDelay = 3 * time.Second
	if _, err := ui.Output(); err != nil {
		stage, _ := os.ReadFile(report + ".stage")
		var failure *exec.ExitError
		if errors.As(err, &failure) {
			for i, name := range []string{"launch", "initial", "settings", "stop", "start", "close"} {
				if strings.TrimSpace(string(stage)) == name || bytes.Contains(failure.Stderr, []byte("service_control_failed stage="+name)) {
					return 160 + i
				}
			}
		}
		if ctx.Err() != nil {
			return 153
		}
		return 152
	}
	data, err := os.ReadFile(report)
	var proof struct {
		Schema                     int
		InitialPID, FinalPID       uint32
		Stopped, Started, Readonly bool
	}
	if err != nil || json.Unmarshal(data, &proof) != nil || proof.Schema != 1 || strconv.Itoa(int(proof.InitialPID)) != initial || !proof.Stopped || !proof.Started || !proof.Readonly {
		return 154
	}
	controller, err := NewInstalledController(filepath.Join(root, "sidraviad.exe"))
	if err != nil {
		return 155
	}
	status, err := controller.Status(ctx)
	if err != nil || status.State != StateRunning || status.PID != proof.FinalPID {
		return 156
	}
	return 42
}

func changeViaManager(t *testing.T, root, action, sid, code, exe string) {
	t.Helper()
	run := func(extra ...string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		args := append([]string{"service", "operator", action}, extra...)
		out, err := exec.CommandContext(ctx, filepath.Join(root, "sidraviamanager.exe"), args...).Output()
		var r struct {
			SchemaVersion                                                                    int
			OK, Applied                                                                      bool
			Action, OperatorSID, ProductCode, ProductVersion, Executable, Confirmation, Code string
		}
		if json.Unmarshal(out, &r) != nil || err != nil || !r.OK || r.SchemaVersion != 1 || r.Action != action || r.OperatorSID != sid || !strings.EqualFold(r.ProductCode, code) || r.ProductVersion == "" || !strings.EqualFold(r.Executable, exe) || r.Applied != (len(extra) > 0) {
			t.Fatalf("installed manager %s applied=%v failed: %v code=%s", action, len(extra) > 0, err, r.Code)
		}
		return r.Confirmation
	}
	confirmation := run()
	if len(confirmation) != 64 {
		t.Fatal("invalid confirmation")
	}
	run("--confirm", confirmation)
}

func checkInstalledProfiles(t *testing.T, ctx context.Context, c *client.Client) {
	t.Helper()
	defer func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}()
	response, err := c.Call(ctx, contract.MethodProfileList, json.RawMessage("{}"))
	if err != nil || !response.OK {
		t.Fatalf("installed profile query: %v", err)
	}
	result, err := contract.DecodeProfileListResult(response.Result)
	if err != nil || len(result.Profiles) != 1 || result.Profiles[0].InstitutionProfileID != "jlu" {
		t.Fatal("unexpected installed profiles")
	}
	for _, tc := range []struct{ method, body, code string }{
		{contract.MethodProfileList, `{"unexpected":true}`, contract.ErrorCodeInvalidArgument},
		{contract.MethodConfigurationList, "{}", contract.ErrorCodeMaintenance},
	} {
		r, err := c.Call(ctx, tc.method, json.RawMessage(tc.body))
		if err != nil || r.OK || r.Error == nil || r.Error.Code != tc.code || len(r.Result) != 0 {
			t.Fatalf("unexpected response to %s: %v", tc.method, err)
		}
	}
	t.Log("installed_profiles=true invalid_profile_request_rejected=true private_catalog_denied=true")
}
