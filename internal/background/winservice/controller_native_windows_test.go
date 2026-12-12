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

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func TestNativeSCMController(t *testing.T) {
	if os.Getenv("SIDRAVIA_TEST_TEMP_SCM_CONTROLLER") != "1" {
		t.Skip("requires the isolated Windows administrator runner")
	}
	ctx := context.Background()
	manager := connectSCMProbe(t)
	operator := newSCMProbeAccount(t)
	other := newSCMProbeAccount(t)
	if operator.sid == other.sid {
		t.Fatal("expected two distinct ordinary SIDs")
	}

	t.Run("minimum_rights_pending_and_idempotency", func(t *testing.T) {
		controller, service := newControllerFixture(t, manager, "slow")
		startRights := uint32(windows.SERVICE_QUERY_STATUS | windows.SERVICE_START)
		stopRights := uint32(windows.SERVICE_QUERY_STATUS | windows.SERVICE_STOP)
		fullRights := startRights | stopRights

		setControllerFixtureRights(t, service, operator.sid, windows.SERVICE_QUERY_STATUS)
		runAsSCMProbeAccount(t, operator, func() {
			status, err := controller.Status(ctx)
			if err != nil || status.State != StateStopped || status.PID != 0 {
				t.Fatalf("query-only status: %+v / %v", status, err)
			}
			if _, started, err := controller.Start(ctx); started || !errors.Is(err, ErrAccessDenied) {
				t.Fatalf("query-only start: started=%t err=%v", started, err)
			}
			if _, submitted, err := controller.Stop(ctx); submitted || !errors.Is(err, ErrAccessDenied) {
				t.Fatalf("query-only idempotent stop: %v", err)
			}
		})

		setControllerFixtureRights(t, service, operator.sid, startRights)
		runAsSCMProbeAccount(t, operator, func() {
			short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			defer cancel()
			status, started, err := controller.Start(short)
			if !started || !errors.Is(err, context.DeadlineExceeded) || status.State != StateStartPending || status.PID != 0 {
				t.Fatalf("submitted start outlived waiting context: %+v started=%t err=%v", status, started, err)
			}
		})

		setControllerFixtureRights(t, service, operator.sid, fullRights)
		var pid uint32
		runAsSCMProbeAccount(t, operator, func() {
			status, submitted, err := controller.Stop(ctx)
			if submitted || !errors.Is(err, ErrTransition) || status.State != StateStartPending {
				t.Fatalf("cannot reverse start: %+v / %v", status, err)
			}
			status, started, err := controller.Start(ctx)
			if err != nil || started || status.State != StateRunning || status.PID == 0 {
				t.Fatalf("join an in-progress start: %+v started=%t err=%v", status, started, err)
			}
			pid = status.PID
			status, started, err = controller.Start(ctx)
			if err != nil || started || status.State != StateRunning || status.PID != pid {
				t.Fatalf("repeat start: %+v started=%t err=%v", status, started, err)
			}
		})

		runAsSCMProbeAccount(t, other, func() {
			if _, err := controller.Status(ctx); !errors.Is(err, ErrAccessDenied) {
				t.Fatalf("second SID status: %v", err)
			}
			if _, started, err := controller.Start(ctx); started || !errors.Is(err, ErrAccessDenied) {
				t.Fatalf("second SID start: started=%t err=%v", started, err)
			}
			if _, submitted, err := controller.Stop(ctx); submitted || !errors.Is(err, ErrAccessDenied) {
				t.Fatalf("second SID stop: %v", err)
			}
		})

		// Only the administrator harness observes the actual process handle.
		process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(process)
		var pendingStop Status
		setControllerFixtureRights(t, service, operator.sid, stopRights)
		runAsSCMProbeAccount(t, operator, func() {
			if _, started, err := controller.Start(ctx); started || !errors.Is(err, ErrAccessDenied) {
				t.Fatalf("stop-only idempotent start: started=%t err=%v", started, err)
			}
			short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			defer cancel()
			status, submitted, err := controller.Stop(short)
			if !submitted || !errors.Is(err, context.DeadlineExceeded) || status.State != StateStopPending || status.PID != 0 {
				t.Fatalf("submitted stop outlived waiting context: %+v / %v", status, err)
			}
			pendingStop = status
		})

		setControllerFixtureRights(t, service, operator.sid, fullRights)
		runAsSCMProbeAccount(t, operator, func() {
			status, started, err := controller.Start(ctx)
			if started || !errors.Is(err, ErrTransition) || status.State != StateStopPending {
				t.Fatalf("cannot reverse stop: %+v started=%t err=%v", status, started, err)
			}
			for i := 0; i < 2; i++ {
				status, submitted, err := controller.Stop(ctx)
				if err != nil || submitted || status.State != StateStopped || status.PID != 0 || status.Win32ExitCode != 0 {
					t.Fatalf("join or repeat stop: %+v / %v", status, err)
				}
			}
		})
		if err := waitProbeProcessExit(process); err != nil {
			t.Fatal(err)
		}
		// Resume the previous wait after another actor has restarted the service.
		// Keep the first process handle open across the restart.
		if err := service.Start(); err != nil {
			t.Fatal(err)
		}
		replacement, err := waitSCMState(service, svc.Running)
		if err != nil || replacement.ProcessId == 0 || replacement.ProcessId == pid {
			t.Fatalf("expected a new SCM generation: %+v err=%v", replacement, err)
		}
		observe, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		current, err := waitForSCMState(observe, service.Handle, pendingStop, StateStopped, pid)
		if !errors.Is(err, ErrTransition) || current.State != StateRunning || current.PID != replacement.ProcessId {
			t.Fatalf("old stop wait observed %+v err=%v", current, err)
		}
		runAsSCMProbeAccount(t, operator, func() {
			actual, err := controller.Status(observe)
			if err != nil || actual.State != StateRunning || actual.PID != replacement.ProcessId {
				t.Fatalf("replacement did not survive: %+v err=%v", actual, err)
			}
		})
		t.Log("stale_stop_wait_rejected=true replacement_running=true")
		t.Log("query_only=verified start_without_stop=verified stop_without_start=verified second_sid_denied=true idempotency=verified opposite_pending=verified parent_deadlines=verified process_exit=0")
	})

	t.Run("missing_and_startup_failure", func(t *testing.T) {
		missing, err := NewController(probePrefix + rand.Text())
		if err != nil {
			t.Fatal(err)
		}
		runAsSCMProbeAccount(t, operator, func() {
			if _, err := missing.Status(ctx); !errors.Is(err, ErrNotFound) {
				t.Fatalf("missing status: %v", err)
			}
			if _, started, err := missing.Start(ctx); started || !errors.Is(err, ErrNotFound) {
				t.Fatalf("missing start: started=%t err=%v", started, err)
			}
			if _, submitted, err := missing.Stop(ctx); submitted || !errors.Is(err, ErrNotFound) {
				t.Fatalf("missing stop: %v", err)
			}
		})

		controller, service := newControllerFixture(t, manager, "fail")
		setControllerFixtureRights(t, service, operator.sid, windows.SERVICE_QUERY_STATUS|windows.SERVICE_START)
		runAsSCMProbeAccount(t, operator, func() {
			status, started, err := controller.Start(ctx)
			if !started || !errors.Is(err, ErrStartFailed) || status.State != StateStopped ||
				status.Win32ExitCode != uint32(windows.ERROR_SERVICE_SPECIFIC_ERROR) || status.ServiceSpecificExitCode != serviceFailureExitCode {
				t.Fatalf("SCM startup failure with an owned submission: %+v started=%t err=%v", status, started, err)
			}
		})
		t.Log("missing=distinct runtime_startup_failure=distinct submitted_ownership_preserved=true")
	})

	t.Run("default_pending_deadline", func(t *testing.T) {
		controller, service := newControllerFixture(t, manager, "wait")
		setControllerFixtureRights(t, service, operator.sid, windows.SERVICE_QUERY_STATUS|windows.SERVICE_START)
		runAsSCMProbeAccount(t, operator, func() {
			begin := time.Now()
			status, started, err := controller.Start(context.Background())
			elapsed := time.Since(begin)
			if !started || !errors.Is(err, context.DeadlineExceeded) || status.State != StateStartPending ||
				elapsed < 29*time.Second || elapsed > 32*time.Second {
				t.Fatalf("background start deadline: %+v started=%t elapsed=%v err=%v", status, started, elapsed, err)
			}
			t.Logf("background_deadline=%v elapsed_ms=%d", controlTimeout, elapsed.Milliseconds())
		})
		// The submitted start can finish after the caller has stopped waiting.
		// Reopen as a query-only operator and compare with an independent SCM handle.
		setControllerFixtureRights(t, service, operator.sid, windows.SERVICE_QUERY_STATUS)
		running, err := waitSCMState(service, svc.Running)
		if err != nil || running.ProcessId == 0 {
			t.Fatalf("late SCM start: %+v err=%v", running, err)
		}
		runAsSCMProbeAccount(t, operator, func() {
			observe, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			actual, err := controller.Status(observe)
			if err != nil || actual.State != StateRunning || actual.PID != running.ProcessId {
				t.Fatalf("query after deadline: %+v want PID %d err=%v", actual, running.ProcessId, err)
			}
			t.Log("late_start_query_only=true scm_pid_match=true")
		})
	})
}

func newControllerFixture(t *testing.T, manager *mgr.Mgr, mode string) (Controller, *mgr.Service) {
	t.Helper()
	name := probePrefix + rand.Text()
	dir := createSCMProbePath(t, name)
	registered := false
	t.Cleanup(func() { cleanUnregisteredSCMProbe(t, dir, registered) })
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(dir, "probe.exe")
	copySCMProbeFile(t, source, executable)
	service := registerSCMProbe(t, manager, name, executable, "-test.run=^TestSCMControllerFixtureProcess$", "--", name, mode)
	registered = true
	controller, err := NewController(name)
	if err != nil {
		t.Fatal(err)
	}
	return controller, service
}

func setControllerFixtureRights(t *testing.T, service *mgr.Service, sid string, rights uint32) {
	t.Helper()
	descriptor, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;0x%X;;;%s)", rights, sid))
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
}

func TestSCMControllerFixtureProcess(t *testing.T) {
	args := flag.Args()
	if len(args) != 2 || !strings.HasPrefix(args[0], probePrefix) {
		t.Skip("isolated SCM controller worker")
	}
	if err := Run(args[0], func(ctx context.Context, ready func()) error {
		switch args[1] {
		case "fail":
			time.Sleep(250 * time.Millisecond)
			return errors.New("synthetic startup failure before ready")
		case "slow":
			time.Sleep(1800 * time.Millisecond)
		case "wait":
			time.Sleep(34 * time.Second)
		default:
			return errors.New("unexpected SCM controller fixture mode")
		}
		ready()
		<-ctx.Done()
		if args[1] == "slow" {
			time.Sleep(1800 * time.Millisecond)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
