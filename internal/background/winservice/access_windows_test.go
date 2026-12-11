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
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	delegatedSCMRights = windows.SERVICE_QUERY_STATUS | windows.SERVICE_START | windows.SERVICE_STOP
	clientPipeRights   = windows.FILE_READ_DATA | windows.FILE_WRITE_DATA | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE
)

func TestNativeSCMAndPipeAccess(t *testing.T) {
	if os.Getenv("SIDRAVIA_TEST_TEMP_SCM_ACCESS") != "1" {
		t.Skip("requires the isolated Windows administrator runner")
	}
	operator := newSCMProbeAccount(t)
	outsider := newSCMProbeAccount(t)
	if operator.sid == outsider.sid {
		t.Fatal("expected two distinct standard-account SIDs")
	}

	manager := connectSCMProbe(t)
	name := probePrefix + rand.Text()
	dir := createSCMProbePath(t, name)
	registered := false
	t.Cleanup(func() { cleanUnregisteredSCMProbe(t, dir, registered) })
	src, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(dir, "probe.exe")
	copySCMProbeFile(t, src, executable)
	service := registerSCMProbe(t, manager, name, executable, "-test.run=^TestSCMAccessServerProcess$", "--", name, operator.sid)
	registered = true

	descriptor, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;0x%X;;;%s)", delegatedSCMRights, operator.sid))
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
	var servicePID uint32

	runAsSCMProbeAccount(t, operator, func() {
		manager := openSCMForProbe(t)
		defer windows.CloseServiceHandle(manager)
		allowed := openSCMServiceForProbe(t, manager, name, delegatedSCMRights)
		defer allowed.Close()
		if err := allowed.Start(); err != nil {
			t.Fatalf("designated SID could not start its service: %v", err)
		}
		status, err := waitSCMState(allowed, svc.Running)
		if err != nil || status.ProcessId == 0 {
			t.Fatalf("wait for designated SID's service start: %+v / %v", status, err)
		}
		servicePID = status.ProcessId
		for _, rights := range []uint32{windows.SERVICE_CHANGE_CONFIG, windows.WRITE_DAC, windows.DELETE} {
			assertSCMRightsDenied(t, manager, name, rights)
		}
	})

	// The fixture administrator retains a handle to verify the worker exits.
	// The designated ordinary SID gets no additional process rights.
	process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, servicePID)
	if err != nil {
		t.Fatalf("hold service fixture process identity: %v", err)
	}
	defer windows.CloseHandle(process)

	runAsSCMProbeAccount(t, outsider, func() {
		manager := openSCMForProbe(t)
		defer windows.CloseServiceHandle(manager)
		for _, rights := range []uint32{windows.SERVICE_QUERY_STATUS, windows.SERVICE_START, windows.SERVICE_STOP} {
			assertSCMRightsDenied(t, manager, name, rights)
		}
		for _, rights := range []uint32{windows.FILE_READ_DATA, windows.FILE_WRITE_DATA, clientPipeRights} {
			pipe, err := openAccessProbePipe(name, rights)
			if err == nil {
				windows.CloseHandle(pipe)
			}
			if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				t.Fatalf("second SID pipe access 0x%x: %v", rights, err)
			}
		}
	})

	runAsSCMProbeAccount(t, operator, func() {
		manager := openSCMForProbe(t)
		defer windows.CloseServiceHandle(manager)
		allowed := openSCMServiceForProbe(t, manager, name, delegatedSCMRights)
		defer allowed.Close()
		before, err := allowed.Query()
		if err != nil || before.State != svc.Running || before.ProcessId != servicePID {
			t.Fatalf("trusted SCM generation: %+v / %v", before, err)
		}
		tooBroad, err := openAccessProbePipe(name, windows.GENERIC_WRITE)
		if err == nil {
			windows.CloseHandle(tooBroad)
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("designated SID unexpectedly has generic pipe write access: %v", err)
		}
		unexpectedInstance, err := createAccessProbePipe(name, nil, false)
		if err == nil {
			windows.CloseHandle(unexpectedInstance)
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("designated SID could create another pipe instance: %v", err)
		}

		pipe, err := openAccessProbePipe(name, clientPipeRights)
		if err != nil {
			t.Fatalf("open designated pipe with mask %#x: %v", clientPipeRights, err)
		}
		defer windows.CloseHandle(pipe)
		var endpointPID uint32
		if err := windows.GetNamedPipeServerProcessId(pipe, &endpointPID); err != nil {
			t.Fatalf("get PID from held pipe handle: %v", err)
		}
		after, err := allowed.Query()
		if err != nil || after.State != svc.Running || endpointPID != before.ProcessId || endpointPID != after.ProcessId {
			t.Fatalf("held pipe peer does not match the same running SCM generation: %v", err)
		}
		observeServiceTokenAccess(t, endpointPID)

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := transferAccessProbeByte(ctx, pipe, 42, true); err != nil {
			t.Fatalf("authenticated synthetic pipe write: %v", err)
		}
		if err := transferAccessProbeByte(ctx, pipe, 99, false); err != nil {
			t.Fatalf("authenticated synthetic pipe read: %v", err)
		}
		if _, err := allowed.Control(svc.Stop); err != nil {
			t.Fatalf("designated SID could not stop its service: %v", err)
		}
		if status, err := waitSCMState(allowed, svc.Stopped); err != nil || status.Win32ExitCode != 0 || status.ServiceSpecificExitCode != 0 {
			t.Fatalf("verify delegated stop: %+v / %v", status, err)
		}
	})
	if err := waitProbeProcessExit(process); err != nil {
		t.Fatal(err)
	}
	t.Logf("pipe_mask=%#x dacl=verified peer_scm_generation=verified duplex=pass delegated_stop=pass process_exit=0", clientPipeRights)
}

func openSCMForProbe(t *testing.T) windows.Handle {
	t.Helper()
	handle, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		t.Fatal(err)
	}
	return handle
}

func openSCMServiceForProbe(t *testing.T, manager windows.Handle, name string, rights uint32) *mgr.Service {
	t.Helper()
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.OpenService(manager, wide, rights)
	if err != nil {
		t.Fatal(err)
	}
	return &mgr.Service{Name: name, Handle: handle}
}

func assertSCMRightsDenied(t *testing.T, manager windows.Handle, name string, rights uint32) {
	t.Helper()
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.OpenService(manager, wide, rights)
	if err == nil {
		windows.CloseServiceHandle(handle)
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("SCM service access 0x%x not denied: %v", rights, err)
	}
}

func observeServiceTokenAccess(t *testing.T, pid uint32) {
	t.Helper()
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	switch {
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		t.Log("service_process_query=denied service_token_query=not_run")
		return
	case err != nil:
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	var token windows.Token
	err = windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token)
	switch {
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		t.Log("service_process_query=allowed service_token_query=denied")
	case err != nil:
		t.Fatal(err)
	default:
		defer token.Close()
		user, err := token.GetTokenUser()
		if err != nil || !user.User.Sid.IsWellKnown(windows.WinLocalServiceSid) {
			t.Fatalf("query service identity: %v", err)
		}
		t.Log("service_process_query=allowed service_token_query=allowed account=LocalService")
	}
}

func TestSCMAccessServerProcess(t *testing.T) {
	args := flag.Args()
	if len(args) != 2 || !strings.HasPrefix(args[0], probePrefix) {
		t.Skip("temporary SCM pipe worker")
	}
	name := args[0]
	if err := Run(name, func(ctx context.Context, ready func()) error {
		sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;LS)(A;;0x%X;;;%s)", clientPipeRights, args[1]))
		if err != nil {
			return err
		}
		sa := windows.SecurityAttributes{SecurityDescriptor: sd}
		sa.Length = uint32(unsafe.Sizeof(sa))
		pipe, err := createAccessProbePipe(name, &sa, true)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(pipe)
		if err := checkAccessProbePipeDACL(pipe, args[1]); err != nil {
			return err
		}
		ready()
		_, err = accessPipeIO(ctx, pipe, func(o *windows.Overlapped, _ *uint32) error {
			err := windows.ConnectNamedPipe(pipe, o)
			if errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
				return nil
			}
			return err
		})
		if err == nil {
			err = transferAccessProbeByte(ctx, pipe, 42, false)
		}
		if err == nil {
			err = transferAccessProbeByte(ctx, pipe, 99, true)
		}
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		<-ctx.Done()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Read the security descriptor back from the live server handle before SCM
// reports readiness. Only the service, SYSTEM and the designated SID may open it.
func checkAccessProbePipeDACL(pipe windows.Handle, designatedSID string) error {
	descriptor, err := windows.GetSecurityInfo(pipe, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("query test pipe DACL: %w", err)
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		return err
	}
	if acl == nil || acl.AceCount != 3 {
		return errors.New("unexpected test pipe DACL")
	}
	var designated bool
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return errors.New("unexpected test pipe ACE type")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		switch {
		case sid.String() == designatedSID:
			if designated || ace.Mask != clientPipeRights {
				return fmt.Errorf("unexpected designated pipe ACE mask %#x", ace.Mask)
			}
			designated = true
		case sid.IsWellKnown(windows.WinLocalSystemSid), sid.IsWellKnown(windows.WinLocalServiceSid):
		default:
			return errors.New("unexpected SID in test pipe DACL")
		}
	}
	if !designated {
		return errors.New("designated SID missing from test pipe DACL")
	}
	return nil
}

func accessProbePipeName(name string) (*uint16, error) {
	return windows.UTF16PtrFromString("\\\\.\\pipe\\" + name)
}

func createAccessProbePipe(name string, sa *windows.SecurityAttributes, first bool) (windows.Handle, error) {
	wide, err := accessProbePipeName(name)
	if err != nil {
		return 0, err
	}
	flags := uint32(windows.PIPE_ACCESS_DUPLEX | windows.FILE_FLAG_OVERLAPPED)
	if first {
		flags |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
	}
	return windows.CreateNamedPipe(wide, flags, windows.PIPE_REJECT_REMOTE_CLIENTS, windows.PIPE_UNLIMITED_INSTANCES, 1024, 1024, 0, sa)
}

func openAccessProbePipe(name string, rights uint32) (windows.Handle, error) {
	wide, err := accessProbePipeName(name)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(wide, rights, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
}

func transferAccessProbeByte(ctx context.Context, pipe windows.Handle, want byte, write bool) error {
	data := []byte{0}
	operation := windows.ReadFile
	if write {
		data[0] = want
		operation = windows.WriteFile
	}
	n, err := accessPipeIO(ctx, pipe, func(o *windows.Overlapped, transferred *uint32) error {
		return operation(pipe, data, transferred, o)
	})
	if err != nil {
		return err
	}
	if n != 1 || data[0] != want {
		return errors.New("unexpected synthetic pipe data")
	}
	return nil
}

func accessPipeIO(ctx context.Context, pipe windows.Handle, start func(*windows.Overlapped, *uint32) error) (uint32, error) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(event)
	var transferred uint32
	o := &windows.Overlapped{HEvent: event}
	err = start(o, &transferred)
	if !errors.Is(err, windows.ERROR_IO_PENDING) {
		return transferred, err
	}
	defer func() {
		windows.CancelIoEx(pipe, o)
		windows.GetOverlappedResult(pipe, o, &transferred, true)
	}()
	for ctx.Err() == nil {
		status, err := windows.WaitForSingleObject(event, 100)
		if err != nil {
			return 0, err
		}
		if status == windows.WAIT_OBJECT_0 {
			err := windows.GetOverlappedResult(pipe, o, &transferred, false)
			return transferred, err
		}
		if status != uint32(windows.WAIT_TIMEOUT) {
			return 0, fmt.Errorf("unexpected overlapped wait status: %d", status)
		}
	}
	return 0, ctx.Err()
}
