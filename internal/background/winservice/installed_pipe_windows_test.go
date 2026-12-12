//go:build sidravia_scm_pipe_probe

package winservice

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sidravia/internal/ipc/transport"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"sidravia/internal/ipc/client"
	"sidravia/internal/ipc/contract"
)

func TestInstalledPipe(t *testing.T) {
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
	controller, err := NewController(serviceName)
	if err != nil {
		t.Fatal(err)
	}
	sid, err := serviceIdentity()
	if err != nil {
		t.Fatal(err)
	}
	operator, other := newSCMProbeAccount(t), newSCMProbeAccount(t)
	installPipeRegistration(t, operator.sid, sid.String())
	grantFixtureControl(t, service, operator.sid)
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
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	var pid uint32
	runAsSCMProbeAccount(t, operator, func() {
		status, submitted, err := controller.Start(ctx)
		if err != nil || !submitted || status.State != StateRunning || status.PID == 0 {
			t.Fatalf("ordinary start: %+v submitted=%v err=%v", status, submitted, err)
		}
		pid = status.PID
		t.Logf("ordinary_start=true pid=%d", pid)
	})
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
	runInstalledClients(t, operator, pid, build)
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
}

func installPipeRegistration(t *testing.T, operator, service string) {
	t.Helper()
	create := func(path string, fresh bool) registry.Key {
		k, exists, err := registry.CreateKey(registry.LOCAL_MACHINE, path, registry.ALL_ACCESS|registry.WOW64_64KEY)
		if err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Cleanup(func() {
				if err := registry.DeleteKey(registry.LOCAL_MACHINE, path); err != nil {
					t.Errorf("cleanup %s: %v", path, err)
				}
			})
		}
		t.Cleanup(func() {
			if err := k.Close(); err != nil {
				t.Error(err)
			}
		})
		if fresh && exists {
			t.Fatalf("refusing existing registration %s", path)
		}
		return k
	}
	create(`SOFTWARE\Sidravia`, false)
	base := create(serviceKey, true)
	acl := fmt.Sprintf("O:BAD:P(A;;KA;;;BA)(A;;KA;;;SY)(A;;KR;;;%s)(A;;KR;;;%s)", operator, service)
	protect := func(k registry.Key, sddl string) {
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatal(err)
		}
		owner, _, err := sd.Owner()
		if err != nil {
			t.Fatal(err)
		}
		dacl, _, err := sd.DACL()
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.SetSecurityInfo(windows.Handle(k), windows.SE_REGISTRY_KEY, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, nil, dacl, nil); err != nil {
			t.Fatal(err)
		}
	}
	protect(base, acl)
	runtime := create(runtimeKey, true)
	protect(runtime, acl+fmt.Sprintf("(A;;0x2;;;%s)", service))
	if err := base.SetStringValue("OperatorSID", operator); err != nil {
		t.Fatal(err)
	}
}

func grantFixtureControl(t *testing.T, service *mgr.Service, operator string) {
	t.Helper()
	old, err := windows.GetSecurityInfo(service.Handle, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	set := func(sd *windows.SECURITY_DESCRIPTOR) error {
		dacl, _, err := sd.DACL()
		if err != nil {
			return err
		}
		return windows.SetSecurityInfo(service.Handle, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	}
	rights := windows.SERVICE_START | windows.SERVICE_STOP | windows.SERVICE_QUERY_STATUS
	acl, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;GA;;;BA)(A;;GA;;;SY)(A;;0x%X;;;%s)", rights, operator))
	if err != nil {
		t.Fatal(err)
	}
	if err := set(acl); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := set(old); err != nil {
			t.Errorf("restore installed service DACL: %v", err)
		}
	})
}

func runInstalledClients(t *testing.T, account scmProbeAccount, pid uint32, build string) {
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
	cmd, err := windows.UTF16FromString(windows.ComposeCommandLine([]string{worker, "-test.run=^TestInstalledClientsWorker$", "--", account.sid, strconv.Itoa(int(pid)), build}))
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
	ok, _, err := scmAccessAdvapi.NewProc("CreateProcessWithLogonW").Call(
		uintptr(unsafe.Pointer(account.username)), uintptr(unsafe.Pointer(local)),
		uintptr(unsafe.Pointer(&account.password[0])), logonWithProfile,
		uintptr(unsafe.Pointer(app)), uintptr(unsafe.Pointer(&cmd[0])), windows.CREATE_NO_WINDOW|windows.CREATE_SUSPENDED,
		0, uintptr(unsafe.Pointer(cwd)), uintptr(unsafe.Pointer(&startup)), uintptr(unsafe.Pointer(&process)))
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
	wait, err := windows.WaitForSingleObject(process.Process, 55_000)
	if err != nil || wait != windows.WAIT_OBJECT_0 {

		t.Fatalf("wait for ordinary read-only worker: %d / %v", wait, err)
	}
	var exit uint32
	if err := windows.GetExitCodeProcess(process.Process, &exit); err != nil || exit != 42 {
		t.Fatalf("ordinary read-only worker exited before result: %d / %v", exit, err)
	}
}

func TestInstalledClientsWorker(t *testing.T) {
	args := flag.Args()
	if len(args) != 3 {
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
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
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
