//go:build sidravia_scm_pipe_probe

package winservice

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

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
		conn, err := Dial(ctx, build, version)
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
		conn, err := Dial(ctx, build, version)
		if err != nil {
			t.Fatalf("ordinary Dial: %v", err)
		}
		c := client.NewConnected(conn, build)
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
