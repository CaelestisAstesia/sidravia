package daemonctl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	launchcontract "sidravia/internal/background/launch"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/contract"
)

func TestProbeRejectsInvalidAuthoritativeStatus(t *testing.T) {
	identity := testIdentity(t)
	for _, tc := range []struct {
		name   string
		status contract.StatusResult
	}{
		{"version", contract.StatusResult{ProductVersion: "2.0.0", BuildID: "build", PID: 1, Mode: "headless"}},
		{"build", contract.StatusResult{ProductVersion: "1.0.0", BuildID: "other", PID: 1, Mode: "headless"}},
		{"pid", contract.StatusResult{ProductVersion: "1.0.0", BuildID: "build", PID: 2, Mode: "headless"}},
		{"mode", contract.StatusResult{ProductVersion: "1.0.0", BuildID: "build", PID: 1, Mode: "unknown"}},
		{"windows-service-is-not-an-application-discovery-target", contract.StatusResult{ProductVersion: "1.0.0", BuildID: "build", PID: 1, Mode: contract.DaemonModeWindowsService}},
		{"headless-owner", contract.StatusResult{ProductVersion: "1.0.0", BuildID: "build", PID: 1, Mode: "headless", DesktopOwnerPID: intPtr(42)}},
		{"desktop-missing-owner", contract.StatusResult{ProductVersion: "1.0.0", BuildID: "build", PID: 1, Mode: "desktop"}},
		{"desktop-zero-owner", contract.StatusResult{ProductVersion: "1.0.0", BuildID: "build", PID: 1, Mode: "desktop", DesktopOwnerPID: intPtr(0)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := testDependencies(func(string) (contract.RuntimeInfo, error) { return runtime(1), nil }, func(context.Context, contract.RuntimeInfo, Identity) (Client, error) {
				return &fakeClient{call: func(string, json.RawMessage) (contract.Response, error) {
					return statusResponseValue(t, tc.status), nil
				}}, nil
			})
			result, err := probe(identity, deps)
			if err != nil || result.State != ProbeUnreachable || result.Status == nil || result.Status.PID != tc.status.PID || result.Status.Mode != tc.status.Mode {
				t.Fatalf("probe=%+v err=%v", result, err)
			}
		})
	}
}

func TestProbeClassifiesRuntimeState(t *testing.T) {
	cases := []struct {
		name string
		read func(string) (contract.RuntimeInfo, error)
		want ProbeState
	}{
		{"missing", func(string) (contract.RuntimeInfo, error) { return contract.RuntimeInfo{}, os.ErrNotExist }, ProbeStopped},
		{"malformed", func(string) (contract.RuntimeInfo, error) { return contract.RuntimeInfo{}, errors.New("bad") }, ProbeMalformed},
		{"unreachable", func(string) (contract.RuntimeInfo, error) { return runtime(1), nil }, ProbeUnreachable},
		{"reachable", func(string) (contract.RuntimeInfo, error) { return runtime(1), nil }, ProbeReachable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			connect := func(context.Context, contract.RuntimeInfo, Identity) (Client, error) {
				return nil, errors.New("unreachable")
			}
			if tc.want == ProbeReachable {
				connect = func(context.Context, contract.RuntimeInfo, Identity) (Client, error) {
					return &fakeClient{call: func(string, json.RawMessage) (contract.Response, error) { return statusResponse(t), nil }}, nil
				}
			}
			got, err := probe(testIdentity(t), testDependencies(tc.read, connect))
			if err != nil || got.State != tc.want {
				t.Fatalf("probe = %#v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestIdentityRejectsEmptyValues(t *testing.T) {
	for _, tc := range []Identity{{}, {ProductVersion: "1.0.0"}, {BuildID: "build"}} {
		if err := tc.validate(); !errors.Is(err, ErrInvalidIdentity) {
			t.Fatalf("validate(%+v) = %v", tc, err)
		}
	}
}

func TestProbeConfirmsStoppedOnlyWithoutDaemonLease(t *testing.T) {
	for _, tc := range []struct {
		name       string
		withRecord bool
		busy       bool
		leaseErr   error
		want       ProbeState
	}{
		{name: "clean stop", want: ProbeStopped},
		{name: "launch has not published", busy: true, want: ProbeUnreachable},
		{name: "dead generation left record", withRecord: true, want: ProbeStopped},
		{name: "live generation with inaccessible IPC", withRecord: true, busy: true, want: ProbeUnreachable},
		{name: "lease cannot be verified", withRecord: true, leaseErr: os.ErrPermission, want: ProbeUnreachable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := testDependencies(func(string) (contract.RuntimeInfo, error) {
				if tc.withRecord {
					return runtime(1), nil
				}
				return contract.RuntimeInfo{}, os.ErrNotExist
			}, func(context.Context, contract.RuntimeInfo, Identity) (Client, error) {
				return nil, errors.New("IPC unavailable")
			})
			deps.singletonBusy = func(_ productlayout.Namespace, path string) (bool, error) {
				if path != "runtime" {
					t.Fatalf("wrong runtime path: %q", path)
				}
				return tc.busy, tc.leaseErr
			}
			got, err := probe(testIdentity(t), deps)
			if err != nil || got.State != tc.want {
				t.Fatalf("probe=%+v err=%v want state %v", got, err, tc.want)
			}
		})
	}
}

func TestIncompatibleGenerationDoesNotConnectOrLaunch(t *testing.T) {
	info := runtime(7)
	info.BuildID = "other"
	connects, launches := 0, 0
	deps := testDependencies(func(string) (contract.RuntimeInfo, error) { return info, nil }, func(context.Context, contract.RuntimeInfo, Identity) (Client, error) {
		connects++
		return nil, errors.New("must not connect")
	})
	deps.launch = func(launchcontract.Options, string) (daemonLaunch, error) { launches++; return daemonLaunch{}, nil }
	result, err := probe(testIdentity(t), deps)
	if err != nil || result.State != ProbeIncompatible || connects != 0 {
		t.Fatalf("probe=%+v err=%v connects=%d", result, err, connects)
	}
	if _, err := connectExistingApplication(context.Background(), testIdentity(t), deps, nil); !errors.Is(err, ErrIncompatibleGeneration) || connects != 0 || launches != 0 {
		t.Fatalf("observation: err=%v connects=%d launches=%d", err, connects, launches)
	}
	if _, err := ensure(testIdentity(t), launchcontract.Headless(), "", deps); !errors.Is(err, ErrIncompatibleGeneration) || connects != 0 || launches != 0 {
		t.Fatalf("ensure err=%v connects=%d launches=%d", err, connects, launches)
	}
}

func TestConnectPassesClientIdentityToTransport(t *testing.T) {
	identity := testIdentity(t)
	info := runtime(7)
	got, err := connectWithDependencies(context.Background(), identity, info, dependencies{connect: func(_ context.Context, gotInfo contract.RuntimeInfo, gotIdentity Identity) (Client, error) {
		if gotInfo != info || gotIdentity != identity {
			t.Fatalf("info=%+v identity=%+v", gotInfo, gotIdentity)
		}
		return &fakeClient{call: func(string, json.RawMessage) (contract.Response, error) { return contract.Response{}, nil }}, nil
	}})
	if err != nil || got == nil {
		t.Fatalf("Connect err=%v client=%v", err, got)
	}
}

func TestConnectExistingStoppedNeverLaunches(t *testing.T) {
	launches := 0
	deps := testDependencies(func(string) (contract.RuntimeInfo, error) { return contract.RuntimeInfo{}, os.ErrNotExist }, func(context.Context, contract.RuntimeInfo, Identity) (Client, error) {
		t.Fatal("connect called")
		return nil, nil
	})
	deps.launch = func(launchcontract.Options, string) (daemonLaunch, error) { launches++; return daemonLaunch{}, nil }
	if _, err := connectExistingApplication(context.Background(), testIdentity(t), deps, nil); !errors.Is(err, ErrDaemonStopped) || launches != 0 {
		t.Fatalf("err=%v launches=%d", err, launches)
	}
}

func registeredServiceLayout(t *testing.T) productlayout.Layout {
	t.Helper()
	// A temporary runtime path alone still observes the real account lease.
	ns, err := productlayout.NewNamespace(fmt.Sprintf("service-test-%d-%d", os.Getpid(), time.Now().UnixNano()))
	if err != nil {
		t.Fatal(err)
	}
	return productlayout.Layout{Namespace: ns, RuntimeInfoPath: filepath.Join(t.TempDir(), "runtime.json")}
}

func writeReplacementRecord(t *testing.T, layout productlayout.Layout) {
	t.Helper()
	info := runtime(7)
	info.SchemaVersion = 1
	info.Endpoint = "ws://127.0.0.1:1/ipc"
	info.Token = strings.Repeat("a", 64)
	info.BuildID = "replacement-build"
	data, err := contract.EncodeRuntimeInfo(info)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.RuntimeInfoPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestConnectRegisteredServiceStopped(t *testing.T) {
	layout := registeredServiceLayout(t)
	identity := testIdentity(t)
	if _, err := connectService(t.Context(), identity, layout); !errors.Is(err, ErrDaemonStopped) {
		t.Fatalf("missing runtime record: %v", err)
	}
	writeReplacementRecord(t, layout)
	if _, err := connectService(t.Context(), identity, layout); !errors.Is(err, ErrDaemonStopped) {
		t.Fatalf("abandoned runtime record: %v", err)
	}
}

func checkIncompatibleService(t *testing.T, layout productlayout.Layout) {
	t.Helper()
	writeReplacementRecord(t, layout)
	if _, err := connectService(t.Context(), testIdentity(t), layout); !errors.Is(err, ErrIncompatibleGeneration) {
		t.Fatalf("replacement runtime record with active lease: %v", err)
	}
}

func TestConnectExistingUsesExactProbedGeneration(t *testing.T) {
	reads, connects := 0, 0
	operation := &fakeClient{call: func(string, json.RawMessage) (contract.Response, error) { return contract.Response{}, nil }}
	deps := testDependencies(func(string) (contract.RuntimeInfo, error) {
		reads++
		return runtime(1), nil
	}, func(_ context.Context, info contract.RuntimeInfo, _ Identity) (Client, error) {
		connects++
		if info.PID != 1 {
			t.Fatalf("connected PID=%d", info.PID)
		}
		if connects == 1 {
			return &fakeClient{call: func(string, json.RawMessage) (contract.Response, error) { return statusResponse(t), nil }}, nil
		}
		return operation, nil
	})
	got, err := connectExistingApplicationPolicy(context.Background(), testIdentity(t), deps, nil, true)
	if err != nil || got.Client != operation || got.Generation != sha256.Sum256([]byte(runtime(1).Token)) || reads != 1 || connects != 2 {
		t.Fatalf("exact verified generation not returned: err=%v reads=%d connects=%d", err, reads, connects)
	}
}

func TestConnectExistingAcceptsDesktopAndRejectsMalformedRuntime(t *testing.T) {
	owner := 42
	desktop := testDependencies(func(string) (contract.RuntimeInfo, error) { return runtime(1), nil }, func(context.Context, contract.RuntimeInfo, Identity) (Client, error) {
		return statusClient(t, "desktop", &owner), nil
	})
	client, err := connectExistingApplication(context.Background(), testIdentity(t), desktop, nil)
	if err != nil || client == nil {
		t.Fatalf("desktop client=%v err=%v", client, err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}

	malformed := testDependencies(func(string) (contract.RuntimeInfo, error) { return contract.RuntimeInfo{}, errors.New("private path") }, nil)
	if _, err := connectExistingApplication(context.Background(), testIdentity(t), malformed, nil); !errors.Is(err, ErrConnectionUnavailable) || strings.Contains(err.Error(), "private") {
		t.Fatalf("malformed err=%v", err)
	}
}

func TestProbeUsesNamespaceForRuntimeInfoPath(t *testing.T) {
	got, err := productlayout.NewNamespace("injected")
	if err != nil {
		t.Fatal(err)
	}
	deps := testDependencies(func(string) (contract.RuntimeInfo, error) {
		return contract.RuntimeInfo{}, os.ErrNotExist
	}, func(context.Context, contract.RuntimeInfo, Identity) (Client, error) { return nil, nil })
	deps.runtimeInfoPath = func(ns productlayout.Namespace) (string, error) {
		got = ns
		return "runtime", nil
	}
	deps.namespace = func() (productlayout.Namespace, error) { return productlayout.NewNamespace("mock-test") }
	if _, err := probe(testIdentity(t), deps); err != nil {
		t.Fatal(err)
	}
	if got.String() != "mock-test" {
		t.Fatalf("runtimeInfoPath namespace = %q, want mock-test", got)
	}
}

func TestCanceledExistingConnectionDoesNotProbe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	reads := 0
	deps := testDependencies(func(string) (contract.RuntimeInfo, error) {
		reads++
		return contract.RuntimeInfo{}, os.ErrNotExist
	}, nil)
	_, err := connectExistingApplication(ctx, testIdentity(t), deps, nil)
	if !errors.Is(err, context.Canceled) || reads != 0 {
		t.Fatalf("canceled read-only connection: err=%v reads=%d", err, reads)
	}
}

func TestExistingConnectionPreservesCancellationAfterSuccessfulProbe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{})
	finished := make(chan error, 1)
	connections := 0
	deps := testDependencies(func(string) (contract.RuntimeInfo, error) { return runtime(1), nil },
		func(connectCtx context.Context, _ contract.RuntimeInfo, _ Identity) (Client, error) {
			connections++
			if connections == 1 {
				return &fakeClient{call: func(string, json.RawMessage) (contract.Response, error) {
					return statusResponse(t), nil
				}}, nil
			}
			close(entered)
			<-connectCtx.Done()
			return nil, connectCtx.Err()
		})
	deps.callTimeout = 5 * time.Second
	identity := testIdentity(t)
	go func() {
		_, err := connectExistingApplication(ctx, identity, deps, nil)
		finished <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("final connection was not attempted")
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("final connection lost cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("final connection ignored cancellation")
	}
}

func TestProbeDistinguishesUnsupportedSessionAtConnectFromStatusFailure(t *testing.T) {
	for _, tc := range []struct {
		stage string
		want  ProbeState
	}{
		{"connect", ProbeIncompatible},
		{"status", ProbeUnreachable},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			deps := testDependencies(func(string) (contract.RuntimeInfo, error) { return runtime(1), nil }, func(context.Context, contract.RuntimeInfo, Identity) (Client, error) {
				if tc.stage == "connect" {
					return nil, contract.ErrUnsupportedSessionMode
				}
				return &fakeClient{call: func(string, json.RawMessage) (contract.Response, error) {
					return contract.Response{}, contract.ErrUnsupportedSessionMode
				}}, nil
			})
			result, err := probe(testIdentity(t), deps)
			if err != nil || result.State != tc.want {
				t.Fatalf("probe=%+v err=%v, want %v", result, err, tc.want)
			}
		})
	}
}

func TestMachineStatusBoundToAuthenticatedPeer(t *testing.T) {
	identity := testIdentity(t)
	for _, tc := range []struct {
		name   string
		change func(*contract.StatusResult)
		want   error
	}{
		{"running", nil, nil},
		{"wrong-pid", func(s *contract.StatusResult) { s.PID++ }, ErrConnectionUnavailable},
		{"wrong-build", func(s *contract.StatusResult) { s.BuildID = "other" }, ErrIncompatibleGeneration},
		{"wrong-version", func(s *contract.StatusResult) { s.ProductVersion = "other" }, ErrIncompatibleGeneration},
		{"application", func(s *contract.StatusResult) { s.Mode = "headless" }, ErrConnectionUnavailable},
		{"stopping", func(s *contract.StatusResult) { s.Status = "stopping" }, ErrConnectionUnavailable},
		{"owner", func(s *contract.StatusResult) { s.DesktopOwnerPID = intPtr(12) }, ErrConnectionUnavailable},
		{"owner-start", func(s *contract.StatusResult) { s.DesktopOwnerStart = "stale" }, ErrConnectionUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := contract.StatusResult{ProductVersion: identity.ProductVersion, BuildID: identity.BuildID, PID: 42, Status: "running", Mode: contract.DaemonModeWindowsService}
			if tc.change != nil {
				tc.change(&status)
			}
			conn := &fakeClient{call: func(method string, payload json.RawMessage) (contract.Response, error) {
				if method != contract.MethodDaemonStatus || string(payload) != "{}" {
					t.Fatalf("unexpected request %s %s", method, payload)
				}
				return statusResponseValue(t, status), nil
			}}
			got, err := inspectMachineStatus(t.Context(), conn, identity, 42)
			if !errors.Is(err, tc.want) {
				t.Fatalf("status error %v, want %v", err, tc.want)
			}
			if tc.want == nil {
				if got.State != ProbeReachable || got.Status == nil || got.Status.PID != 42 || got.Info != (contract.RuntimeInfo{}) {
					t.Fatalf("unexpected result %+v", got)
				}
			} else if got.Status != nil || got.State == ProbeReachable {
				t.Fatalf("accepted invalid status %+v", got)
			}
		})
	}
}

func TestMachineServiceBlocksApplicationDiscoveryAndLaunch(t *testing.T) {
	deps := testDependencies(func(string) (contract.RuntimeInfo, error) {
		t.Fatal("read user runtime for machine service")
		return contract.RuntimeInfo{}, nil
	}, nil)
	deps.runtimeInfoPath = func(productlayout.Namespace) (string, error) {
		return installedRuntimePath(productlayout.Layout{RuntimeInfoPath: "stale"}, productlayout.Installation{
			DataMode: productlayout.ModeInstalled, Package: "msi", UpdateMethod: "unavailable", CommandOwner: "system",
		}, true)
	}
	deps.launch = func(launchcontract.Options, string) (daemonLaunch, error) {
		t.Fatal("launched application daemon for machine service")
		return daemonLaunch{}, nil
	}
	identity := testIdentity(t)
	if _, err := ensureInContext(t.Context(), identity, headlessOptions(productlayout.Namespace{}), "", productlayout.Namespace{}, deps); !errors.Is(err, errMachineService) {
		t.Fatalf("launch: %v", err)
	}
	if _, err := connectExistingApplicationPolicy(t.Context(), identity, deps, nil, false); !errors.Is(err, errMachineService) {
		t.Fatalf("observation: %v", err)
	}
}

func TestMSIApplicationRuntimeRequiresKnownOwnerAndNoService(t *testing.T) {
	layout := productlayout.Layout{RuntimeInfoPath: "user-runtime"}
	facts := productlayout.Installation{DataMode: productlayout.ModeInstalled, Package: "msi", UpdateMethod: "application", CommandOwner: "user"}
	if got, err := installedRuntimePath(layout, facts, false); err != nil || got != layout.RuntimeInfoPath {
		t.Fatalf("user path: %q, %v", got, err)
	}
	facts.CommandOwner = "system"
	facts.UpdateMethod = "unavailable"
	if got, err := installedRuntimePath(layout, facts, false); err != nil || got != layout.RuntimeInfoPath {
		t.Fatalf("system application: %q %v", got, err)
	}
	facts.CommandOwner = ""
	if got, err := installedRuntimePath(layout, facts, false); !errors.Is(err, ErrInstallationMismatch) || got != "" {
		t.Fatalf("ambiguous ownership: %q, %v", got, err)
	}
}
