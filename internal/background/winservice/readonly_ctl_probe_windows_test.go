//go:build sidravia_scm_pipe_probe

package winservice

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"sidravia/internal/installation/startgate"
)

func TestNativeReadOnlyPipeCTL(t *testing.T) {
	inputCTL := os.Getenv("SIDRAVIA_TEST_NATIVE_CTL")
	if inputCTL == "" {
		t.Skip("requires the isolated x64 Windows SCM probe and its built product CTL")
	}
	fixture := newReadOnlyClientFixture(t, map[string]string{"sidraviactl.exe": inputCTL})
	pid, process := fixture.start(t)
	result := runCTLProbeOrdinaryWorker(t, fixture.designated, fixture.dir, fixture.worker)
	if result.Status != 0 || !strings.Contains(result.StatusText, "windows_service") ||
		!strings.Contains(result.StatusText, fmt.Sprintf("PID：%d", pid)) {
		t.Fatalf("ordinary product CTL daemon status failed: %d %q session=%d gate=%s global=%s local=%s", result.Status, result.StatusText, result.Session, result.EntryGate, result.GlobalMutex, result.LocalMutex)
	}
	if !strings.Contains(result.WatchText, "Session 已移除："+nativeCTLProbeEvent) {
		t.Fatalf("ordinary product CTL watch did not render the typed state event: %q", result.WatchText)
	}
	fixture.stop(t, process)
	t.Log("actual_ctl=daemon_status_and_auth_watch typed_event=rendered designated_sid=query_only ordinary_other_sid=denied protected_publication=removed")
}

type readOnlyClientFixture struct {
	service     *mgr.Service
	designated  scmProbeAccount
	dir, worker string
}

func newReadOnlyClientFixture(t *testing.T, artifacts map[string]string) readOnlyClientFixture {
	t.Helper()
	manager := connectSCMProbe(t)
	designated := newSCMProbeAccount(t)
	t.Cleanup(func() { deleteCTLProbeProfile(t, designated) })
	other := newSCMProbeAccount(t)
	name := probePrefix + rand.Text()
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, name)
	worker := filepath.Join(dir, "worker.exe")
	service, err := manager.CreateService(name, worker, mgr.Config{
		StartType: mgr.StartManual, ServiceStartName: "NT SERVICE\\" + name, SidType: windows.SERVICE_SID_TYPE_UNRESTRICTED,
	}, "-test.run=^TestReadOnlyPipeServiceWorker$", "--", name, designated.sid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanSCMProbe(t, manager, service, worker) })
	serviceSID, _, _, err := windows.LookupSID("", "NT SERVICE\\"+name)
	if err != nil {
		t.Fatal(err)
	}
	const adminFiles = "D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)"
	createSCMTestDirectory(t, dir, adminFiles+fmt.Sprintf("(A;OICI;0x1200A9;;;%s)(A;OICI;0x1200A9;;;%s)", serviceSID, designated.sid))
	createSCMTestDirectory(t, filepath.Join(dir, "client"), adminFiles+fmt.Sprintf("(A;OICI;FA;;;%s)", designated.sid))
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copySCMProbeFile(t, source, worker)
	for name, input := range artifacts {
		copySCMProbeFile(t, input, filepath.Join(dir, name))
	}
	if err := setProbeDACL(service.Handle, windows.SE_SERVICE, fmt.Sprintf("D:P(A;;GA;;;BA)(A;;GA;;;SY)(A;;0x4;;;%s)", designated.sid)); err != nil {
		t.Fatal(err)
	}
	createReadOnlyProbeRegistry(t, name, designated.sid, serviceSID.String())

	runAsSCMProbeAccount(t, other, func() {
		if _, _, err := FindReadOnlyPipe(); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("different ordinary SID unexpectedly gained read-only registration access: %v", err)
		}
	})
	runAsSCMProbeAccount(t, designated, func() {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, probeRegistry+`\Runtime`, registry.SET_VALUE|registry.WOW64_64KEY)
		if err == nil {
			key.Close()
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("designated SID could write the service runtime publication: %v", err)
		}
	})

	return readOnlyClientFixture{service: service, designated: designated, dir: dir, worker: worker}
}

func (fixture readOnlyClientFixture) start(t *testing.T) (uint32, windows.Handle) {
	t.Helper()
	service := fixture.service
	if err := service.Start(); err != nil {
		t.Fatal(err)
	}
	status, err := waitSCMState(service, svc.Running)
	if err != nil || status.ProcessId == 0 {
		t.Fatalf("start probe service: %+v / %v", status, err)
	}
	process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, status.ProcessId)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(process) })
	return status.ProcessId, process
}

func (fixture readOnlyClientFixture) stop(t *testing.T, process windows.Handle) {
	t.Helper()
	service := fixture.service
	if _, err := service.Control(svc.Stop); err != nil {
		t.Fatal(err)
	}
	stopped, err := waitSCMState(service, svc.Stopped)
	if err != nil || stopped.Win32ExitCode != 0 || stopped.ServiceSpecificExitCode != 0 {
		t.Fatalf("stop probe service: %+v / %v", stopped, err)
	}
	if err := waitProbeProcessExit(process); err != nil {
		t.Fatal(err)
	}
	if _, err := readProbePublication(); !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		t.Fatalf("stopped worker left a runtime publication: %v", err)
	}
}

func createReadOnlyProbeRegistry(t *testing.T, service, designated, serviceSID string) {
	t.Helper()
	base, existing, err := registry.CreateKey(registry.LOCAL_MACHINE, probeRegistry, registry.ALL_ACCESS|registry.WOW64_64KEY)
	if err != nil || existing {
		if err == nil {
			base.Close()
		}
		t.Fatalf("initialize a fresh isolated machine registry key: %v", err)
	}
	t.Cleanup(func() {
		if err := registry.DeleteKey(registry.LOCAL_MACHINE, probeRegistry); err != nil {
			t.Errorf("delete isolated machine key: %v", err)
		}
	})
	defer base.Close()
	const adminRegistry = "D:P(A;CI;KA;;;BA)(A;CI;KA;;;SY)"
	if err := setProbeDACL(windows.Handle(base), windows.SE_REGISTRY_KEY, adminRegistry); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Registration", "Runtime"} {
		child, _, err := registry.CreateKey(base, name, registry.ALL_ACCESS|registry.WOW64_64KEY)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := registry.DeleteKey(registry.LOCAL_MACHINE, probeRegistry+`\`+name); err != nil {
				t.Errorf("delete isolated machine subkey: %v", err)
			}
		})
		acl := adminRegistry + fmt.Sprintf("(A;;0x1;;;%s)", designated)
		if name == "Runtime" {
			acl += fmt.Sprintf("(A;;0x2;;;%s)", serviceSID)
		} else if err := child.SetStringValue("ServiceName", service); err != nil {
			child.Close()
			t.Fatal(err)
		}
		err = errors.Join(setProbeDACL(windows.Handle(child), windows.SE_REGISTRY_KEY, acl), child.Close())
		if err != nil {
			t.Fatal(err)
		}
	}
}

func setProbeDACL(handle windows.Handle, kind windows.SE_OBJECT_TYPE, sddl string) error {
	desc, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	dacl, _, err := desc.DACL()
	if err != nil {
		return err
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION)
	if kind == windows.SE_REGISTRY_KEY {
		info |= windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	return windows.SetSecurityInfo(handle, kind, info, nil, nil, dacl, nil)
}

type ctlProbeResult struct {
	Status      int
	StatusText  string
	WatchText   string
	EntryGate   string
	GlobalMutex string
	LocalMutex  string
	Session     uint32
}

func runCTLProbeOrdinaryWorker(t *testing.T, account scmProbeAccount, dir, worker string) ctlProbeResult {
	t.Helper()
	runReadOnlyProbeWorker(t, account, dir, worker, "TestReadOnlyPipeCTLWorker")
	data, err := os.ReadFile(filepath.Join(dir, "client", "ctl-result.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result ctlProbeResult
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func runReadOnlyProbeWorker(t *testing.T, account scmProbeAccount, dir, worker, testName string) {
	t.Helper()
	app, err := windows.UTF16PtrFromString(worker)
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := windows.UTF16FromString(windows.ComposeCommandLine([]string{worker, "-test.run=^" + testName + "$", "--", account.sid}))
	if err != nil {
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
		uintptr(unsafe.Pointer(app)), uintptr(unsafe.Pointer(&cmd[0])), windows.CREATE_NO_WINDOW,
		0, uintptr(unsafe.Pointer(cwd)), uintptr(unsafe.Pointer(&startup)), uintptr(unsafe.Pointer(&process)))
	runtime.KeepAlive(cmd)
	runtime.KeepAlive(account)
	if ok == 0 {
		t.Fatalf("start ordinary read-only worker: %v", err)
	}
	defer windows.CloseHandle(process.Process)
	defer windows.CloseHandle(process.Thread)
	wait, err := windows.WaitForSingleObject(process.Process, 30_000)
	if err != nil || wait != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(process.Process, 1)
		t.Fatalf("wait for ordinary read-only worker: %d / %v", wait, err)
	}
	var exit uint32
	if err := windows.GetExitCodeProcess(process.Process, &exit); err != nil || exit != 0 {
		t.Fatalf("ordinary read-only worker exited before result: %d / %v", exit, err)
	}
}

func TestReadOnlyPipeCTLWorker(t *testing.T) {
	args := flag.Args()
	if len(args) != 1 || !strings.HasPrefix(args[0], "S-1-5-21-") {
		t.Skip("isolated read-only CTL worker")
	}
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil || user.User.Sid.String() != args[0] || token.IsElevated() {
		t.Fatal("unexpected ordinary client process identity")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(exe)
	ctl := filepath.Join(dir, "sidraviactl.exe")
	query, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	output, err := exec.CommandContext(query, ctl, "daemon", "status").CombinedOutput()
	cancel()
	result := ctlProbeResult{StatusText: string(output)}
	if release, gateErr := startgate.AcquireRun(); gateErr != nil {
		result.EntryGate = ctlProbeWindowsError(gateErr)
	} else {
		result.EntryGate = "ok"
		release()
	}
	result.GlobalMutex = ctlProbeMutex("Global")
	result.LocalMutex = ctlProbeMutex("Local")
	_ = windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &result.Session)
	if err != nil {
		result.Status = 1
	}
	watch, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	output, _ = exec.CommandContext(watch, ctl, "auth", "watch").CombinedOutput()
	cancel()
	result.WatchText = string(output)
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "client", "ctl-result.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func deleteCTLProbeProfile(t *testing.T, account scmProbeAccount) {
	t.Helper()
	sid, err := windows.UTF16PtrFromString(account.sid)
	if err != nil {
		t.Error(err)
		return
	}
	ok, _, err := windows.NewLazySystemDLL("userenv.dll").NewProc("DeleteProfileW").Call(uintptr(unsafe.Pointer(sid)), 0, 0)
	if ok == 0 && !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && !errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		t.Errorf("delete ordinary CTL fixture profile: %v", err)
	}
}

func ctlProbeMutex(scope string) string {
	name, err := windows.UTF16PtrFromString(scope + "\\SidraviaCtlProbe-" + rand.Text())
	if err != nil {
		return "invalid_name"
	}
	h, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		return ctlProbeWindowsError(err)
	}
	defer windows.CloseHandle(h)
	state, err := windows.WaitForSingleObject(h, 0)
	if err != nil {
		return ctlProbeWindowsError(err)
	}
	return fmt.Sprintf("wait_%d", state)
}

func ctlProbeWindowsError(err error) string {
	var code windows.Errno
	if errors.As(err, &code) {
		return fmt.Sprintf("win32_%d", code)
	}
	return "non_win32_error"
}
