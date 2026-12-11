package winservice

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	handshakeHello     = 0x11
	handshakeAccepted  = 0x12
	handshakeDenied    = 0x13
	handshakeMarker    = 0x14
	handshakeConfirmed = 0x15
)

type pipeCallerObservation struct {
	Session     uint32
	CallerSID   string
	Level       uint32
	Reverted    bool
	MarkerReads int
}

type pipeCallerFixture struct {
	service *mgr.Service
	dir     string
}

func TestNativeSCMPipeCaller(t *testing.T) {
	if os.Getenv("SIDRAVIA_TEST_TEMP_SCM_CALLER") != "1" {
		t.Skip("requires the isolated Windows x64 administrator runner")
	}
	manager := connectSCMProbe(t)
	designated := newSCMProbeAccount(t)
	other := newSCMProbeAccount(t)
	if designated.sid == other.sid {
		t.Fatal("the two ordinary probe accounts must have separate SIDs")
	}

	t.Run("designated_acl_and_token_match", func(t *testing.T) {
		fixture := newPipeCallerFixture(t, manager, designated.sid, "")
		first := fixture.start(t)
		runAsSCMProbeAccount(t, other, func() {
			pipe, err := openAccessProbePipe(fixture.service.Name, clientPipeRights)
			if err == nil {
				windows.CloseHandle(pipe)
			}
			if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				t.Fatalf("separate ordinary SID was not denied by the production-shaped ACL: %v", err)
			}
		})

		old := fixture.exchange(t, designated, true)
		defer windows.CloseHandle(old)
		fixture.observe(t, designated.sid, 1)
		fixture.stop(t, first)

		second := fixture.start(t)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var stale [1]byte
		n, err := accessPipeIO(ctx, old, func(o *windows.Overlapped, transferred *uint32) error {
			return windows.ReadFile(old, stale[:], transferred, o)
		})
		if n != 0 || !(errors.Is(err, windows.ERROR_BROKEN_PIPE) ||
			errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) || errors.Is(err, windows.ERROR_NO_DATA)) {
			t.Fatalf("old pipe handle survived service replacement: bytes=%d err=%v", n, err)
		}

		fresh := fixture.exchange(t, designated, true)
		defer windows.CloseHandle(fresh)
		fixture.observe(t, designated.sid, 1)
		fixture.stop(t, second)
		t.Log("window_acl=second_sid_denied old_handle_after_restart=unusable fresh_handshake=accepted")
	})

	t.Run("caller_sid_mismatch_despite_test_acl", func(t *testing.T) {
		// Deliberately add the second SID to this test pipe's DACL. The service
		// still expects the designated SID from its administrator-owned fixture.
		fixture := newPipeCallerFixture(t, manager, designated.sid, other.sid)
		process := fixture.start(t)
		pipe := fixture.exchange(t, other, false)
		defer windows.CloseHandle(pipe)
		fixture.observe(t, other.sid, 0)
		fixture.stop(t, process)
		t.Log("test_acl=second_sid_admitted actual_token=second_sid mismatched_handshake=rejected marker_writes=0")
	})
}

func newPipeCallerFixture(t *testing.T, manager *mgr.Mgr, designated, extra string) pipeCallerFixture {
	t.Helper()
	name := probePrefix + rand.Text()
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, name)
	exe := filepath.Join(dir, "probe.exe")
	account := "NT SERVICE\\" + name
	allowed := designated
	if extra != "" {
		allowed += "," + extra
	}
	service, err := manager.CreateService(name, exe, mgr.Config{
		StartType: mgr.StartManual, ServiceStartName: account, SidType: windows.SERVICE_SID_TYPE_UNRESTRICTED,
	}, "-test.run=^TestSCMPipeCallerWorker$", "--", name, designated, allowed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanSCMProbe(t, manager, service, exe) })

	serviceSID, _, _, err := windows.LookupSID("", account)
	if err != nil {
		t.Fatal(err)
	}
	const adminDACL = "D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)"
	createSCMTestDirectory(t, dir, adminDACL+fmt.Sprintf("(A;OICI;0x1200A9;;;%s)", serviceSID))
	createSCMTestDirectory(t, filepath.Join(dir, "result"), adminDACL+fmt.Sprintf("(A;OICI;FA;;;%s)", serviceSID))
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copySCMProbeFile(t, source, exe)

	var queryACL strings.Builder
	queryACL.WriteString("D:P(A;;GA;;;BA)(A;;GA;;;SY)")
	for _, sid := range strings.Split(allowed, ",") {
		fmt.Fprintf(&queryACL, "(A;;0x%X;;;%s)", windows.SERVICE_QUERY_STATUS, sid)
	}
	descriptor, err := windows.SecurityDescriptorFromString(queryACL.String())
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetSecurityInfo(service.Handle, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	return pipeCallerFixture{service: service, dir: dir}
}

func (fixture pipeCallerFixture) start(t *testing.T) windows.Handle {
	t.Helper()
	path := filepath.Join(fixture.dir, "result", "caller.json")
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := fixture.service.Start(); err != nil {
		t.Fatal(err)
	}
	running, err := waitSCMState(fixture.service, svc.Running)
	if err != nil || running.ProcessId == 0 {
		t.Fatalf("wait for the virtual-service probe: %+v / %v", running, err)
	}
	process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, running.ProcessId)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(process) })
	return process
}

func (fixture pipeCallerFixture) stop(t *testing.T, process windows.Handle) {
	t.Helper()
	if _, err := fixture.service.Control(svc.Stop); err != nil {
		t.Fatal(err)
	}
	stopped, err := waitSCMState(fixture.service, svc.Stopped)
	if err != nil || stopped.Win32ExitCode != 0 || stopped.ServiceSpecificExitCode != 0 {
		t.Fatalf("probe stop failed: %+v / %v", stopped, err)
	}
	if err := waitProbeProcessExit(process); err != nil {
		t.Fatal(err)
	}
}

func (fixture pipeCallerFixture) exchange(t *testing.T, client scmProbeAccount, authorized bool) windows.Handle {
	t.Helper()
	var pipe windows.Handle
	runAsSCMProbeAccount(t, client, func() {
		manager := openSCMForProbe(t)
		defer windows.CloseServiceHandle(manager)
		service := openSCMServiceForProbe(t, manager, fixture.service.Name, windows.SERVICE_QUERY_STATUS)
		defer service.Close()
		before, err := service.Query()
		if err != nil || before.State != svc.Running || before.ProcessId == 0 {
			t.Fatalf("SCM before opening the pipe: %v", err)
		}
		pipe, err = openAccessProbePipe(fixture.service.Name, clientPipeRights)
		if err != nil {
			t.Fatal(err)
		}
		success := false
		defer func() {
			if !success {
				windows.CloseHandle(pipe)
			}
		}()
		var pid uint32
		if err := windows.GetNamedPipeServerProcessId(pipe, &pid); err != nil {
			t.Fatal(err)
		}
		after, err := service.Query()
		if err != nil || after.State != svc.Running || before.ProcessId != pid || after.ProcessId != pid {
			t.Fatalf("held pipe handle did not match the SCM process generation: %v", err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := transferAccessProbeByte(ctx, pipe, handshakeHello, true); err != nil {
			t.Fatal(err)
		}
		if !authorized {
			if err := transferAccessProbeByte(ctx, pipe, handshakeDenied, false); err != nil {
				t.Fatalf("read the rejection before any marker: %v", err)
			}
			success = true
			return
		}
		for _, stage := range []struct {
			value byte
			write bool
		}{
			{handshakeAccepted, false}, {handshakeMarker, true}, {handshakeConfirmed, false},
		} {
			if err := transferAccessProbeByte(ctx, pipe, stage.value, stage.write); err != nil {
				t.Fatalf("authorized handshake stage %#x: %v", stage.value, err)
			}
		}
		success = true
	})
	return pipe
}

func (fixture pipeCallerFixture) observe(t *testing.T, expectedSID string, expectedMarkers int) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixture.dir, "result", "caller.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result pipeCallerObservation
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Session != 0 || result.CallerSID != expectedSID || result.Level != windows.SecurityIdentification ||
		!result.Reverted || result.MarkerReads != expectedMarkers {
		t.Fatalf("caller SID match=%t level=%d reverted=%t markers=%d session=%d",
			result.CallerSID == expectedSID, result.Level, result.Reverted, result.MarkerReads, result.Session)
	}
	t.Logf("observed_token_sid=matches_expected level=identification reverted_to_virtual_service=true marker_reads=%d", result.MarkerReads)
}

func TestSCMPipeCallerWorker(t *testing.T) {
	args := flag.Args()
	if len(args) != 3 || !strings.HasPrefix(args[0], probePrefix) {
		t.Skip("isolated virtual-service handshake worker")
	}
	if err := Run(args[0], func(ctx context.Context, ready func()) error {
		return servePipeCallerProbe(ctx, ready, args[0], args[1], strings.Split(args[2], ","))
	}); err != nil {
		t.Fatal(err)
	}
}

func servePipeCallerProbe(ctx context.Context, ready func(), name, designated string, permitted []string) error {
	serviceSID, _, _, err := windows.LookupSID("", "NT SERVICE\\"+name)
	if err != nil {
		return err
	}
	serviceUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !windows.EqualSid(serviceUser.User.Sid, serviceSID) {
		return errors.New("unexpected process token for virtual service")
	}

	var dacl strings.Builder
	fmt.Fprintf(&dacl, "D:P(A;;GA;;;SY)(A;;GA;;;%s)", serviceSID)
	for _, sid := range permitted {
		fmt.Fprintf(&dacl, "(A;;0x%X;;;%s)", clientPipeRights, sid)
	}
	descriptor, err := windows.SecurityDescriptorFromString(dacl.String())
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: descriptor}
	sa.Length = uint32(unsafe.Sizeof(sa))
	pipe, err := createAccessProbePipe(name, &sa, true)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(pipe)
	ready()

	_, err = accessPipeIO(ctx, pipe, func(o *windows.Overlapped, _ *uint32) error {
		err := windows.ConnectNamedPipe(pipe, o)
		if errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			return nil
		}
		return err
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	}
	if err := transferAccessProbeByte(ctx, pipe, handshakeHello, false); err != nil {
		return err
	}
	caller, level, err := identifyPipeProbeCaller(pipe, serviceSID)
	if err != nil {
		return err
	}
	observation := pipeCallerObservation{CallerSID: caller, Level: level, Reverted: true}
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &observation.Session); err != nil {
		return err
	}
	reply := byte(handshakeDenied)
	if caller == designated {
		if err := transferAccessProbeByte(ctx, pipe, handshakeAccepted, true); err != nil {
			return err
		}
		if err := transferAccessProbeByte(ctx, pipe, handshakeMarker, false); err != nil {
			return err
		}
		observation.MarkerReads = 1
		reply = handshakeConfirmed
	}
	payload, err := json.Marshal(observation)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(exe), "result", "caller.json"), payload, 0o600); err != nil {
		return err
	}
	if err := transferAccessProbeByte(ctx, pipe, reply, true); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func identifyPipeProbeCaller(pipe windows.Handle, serviceSID *windows.SID) (string, uint32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ok, _, err := scmAccessAdvapi.NewProc("ImpersonateNamedPipeClient").Call(uintptr(pipe))
	if ok == 0 {
		return "", 0, fmt.Errorf("identify the last message's pipe caller: %w", err)
	}
	sid, level, queryErr := queryPipeProbeThreadToken()
	if err := windows.RevertToSelf(); err != nil {
		// We cannot reuse this native thread or continue serving if Windows
		// failed to restore the process identity.
		os.Exit(65)
	}
	if queryErr != nil {
		return "", 0, queryErr
	}
	var token windows.Token
	if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &token); !errors.Is(err, windows.ERROR_NO_TOKEN) {
		if err == nil {
			token.Close()
		}
		return "", 0, errors.New("thread still has an impersonation token after reversion")
	}
	effectiveUser, err := windows.GetCurrentThreadEffectiveToken().GetTokenUser()
	if err != nil || !windows.EqualSid(effectiveUser.User.Sid, serviceSID) {
		return "", 0, errors.New("service identity was not restored on the locked thread")
	}
	if level != windows.SecurityIdentification {
		return "", 0, fmt.Errorf("expected SecurityIdentification token, got %d", level)
	}
	return sid, level, nil
}

func queryPipeProbeThreadToken() (sid string, level uint32, resultErr error) {
	var token windows.Token
	if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &token); err != nil {
		return "", 0, err
	}
	defer func() { resultErr = errors.Join(resultErr, token.Close()) }()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", 0, err
	}
	var returned uint32
	if err := windows.GetTokenInformation(token, windows.TokenImpersonationLevel,
		(*byte)(unsafe.Pointer(&level)), uint32(unsafe.Sizeof(level)), &returned); err != nil {
		return "", 0, err
	}
	return user.User.Sid.String(), level, nil
}
