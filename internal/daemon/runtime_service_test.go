package daemon

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/connection/environment"
	"sidravia/internal/installation/layout"
	"sidravia/internal/ipc/client"
	"sidravia/internal/ipc/contract"
	"sidravia/internal/ipc/transport"
)

func TestServiceUsesSharedApplicationWithoutUserRuntime(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "APPDATA", "LOCALAPPDATA", "USERPROFILE"} {
		t.Setenv(name, root)
	}
	exe := t.TempDir()
	paths := layout.Layout{
		Mode:                         layout.ModeInstalled,
		ExecutableDirectory:          exe,
		InstitutionProfilesDirectory: filepath.Join(exe, "institution-profiles"),
		ConfigurationsPath:           filepath.Join(t.TempDir(), "private", layout.ConfigurationsFileName),
	}
	open := func() (*composedRuntime, error) {
		return constructProductionSystem(t.Context(), discardLogger(), "version", "build", &paths)
	}
	if _, err := open(); err == nil {
		t.Fatal("accepted missing profile directory")
	}
	writeTestProfile(t, paths.InstitutionProfilesDirectory, "jlu.json", validJLUProfile(t))
	rt, err := open()
	if err != nil {
		t.Fatal(err)
	}
	observer, runner := newFakeObserver(), newFakeHostRunner()
	if rt.observer == nil || rt.snapshotSink == nil || rt.shutdown == nil || rt.launchOptions.SkipAutoLogin || rt.stopCh != nil || rt.desktopOwner != nil {
		t.Fatal("service must use the network/supervisor lifecycle without desktop control")
	}
	if !rt.hostCfg.WindowsService || rt.hostCfg.ServeLocal == nil || rt.hostCfg.RuntimeInfoPath != "" || rt.hostCfg.Handler != nil || rt.hostCfg.Token != "" || rt.hostCfg.AllowUnsupportedProtectionFallback {
		t.Fatal("service must publish only a local pipe")
	}

	// Drive the real service dispatcher without using host networking or an
	// installed service. Native pipe authentication is tested separately.
	observer.addSnapshot(environment.NewSnapshot(7, time.Unix(100, 0), nil))
	rt.observer, rt.hostRunner = observer, runner.run
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := runRuntime(rt, ctx)
	defer func() {
		cancel()
		if err := waitForRuntimeResult(t, done); err != nil {
			t.Errorf("service shutdown: %v", err)
		}
		select {
		case <-observer.done:
		default:
			t.Error("service returned before observer stopped")
		}
	}()
	waitForSignal(t, runner.started, "service host")
	waitForSignal(t, observer.started, "service network observer")
	local, remote := net.Pipe()
	go rt.hostCfg.ServeLocal(ctx, transport.Stream(remote))
	c := client.NewConnected(transport.Stream(local), "build")
	defer c.Close()
	for _, method := range []string{contract.MethodProfileList, contract.MethodOrdinaryAutomationGet, contract.MethodDaemonIssues, contract.MethodConfigurationList, contract.MethodSessionList, contract.MethodDaemonStop, contract.MethodDaemonStatus} {
		response, err := c.Call(ctx, method, json.RawMessage("{}"))
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		if method == contract.MethodDaemonStop {
			if response.OK || response.Error == nil || response.Error.Code != contract.ErrorCodeMaintenance {
				t.Fatal("client could stop SCM runtime")
			}
		} else if !response.OK {
			t.Fatalf("%s: %v", method, response.Error)
		}
	}
	for {
		response, err := c.Call(ctx, contract.MethodNetworkInterfaces, json.RawMessage("{}"))
		if err != nil || !response.OK {
			t.Fatalf("network observation: %v / %v", err, response.Error)
		}
		snapshot, err := contract.DecodeNetworkInterfacesResult(response.Result)
		if err != nil {
			t.Fatal(err)
		}
		if snapshot.Available && snapshot.Revision == 7 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("missing network snapshot")
		case <-time.After(time.Millisecond):
		}
	}
	// Subscription owns a separate connection. It must observe the same
	// snapshot as RPC without granting maintenance or SCM lifetime control.
	reader, writer := net.Pipe()
	subscriberDone := make(chan struct{})
	go func() {
		defer close(subscriberDone)
		rt.hostCfg.ServeLocal(ctx, transport.Stream(writer))
	}()
	events := client.NewConnected(transport.Stream(reader), "build")
	defer events.Close()
	boot, stream, err := events.SubscribeStateEvents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !boot.Network.Available || boot.Network.Revision != 7 || len(boot.Sessions.Sessions) != 0 {
		t.Fatal("subscription did not bootstrap from the service snapshot")
	}
	for _, method := range []string{contract.MethodDaemonStop, contract.MethodUpdatePrepare} {
		response, err := c.Call(ctx, method, json.RawMessage("{}"))
		if err != nil || response.OK || response.Error == nil || response.Error.Code != contract.ErrorCodeMaintenance {
			t.Fatalf("expected %s rejection with active subscriber: %v / %v", method, err, response.Error)
		}
	}
	if err := rt.snapshotSink.ApplySystemNetworkSnapshot(ctx, environment.NewSnapshot(8, time.Unix(101, 0), nil)); err != nil {
		t.Fatal(err)
	}
	event, err := stream.Next(ctx)
	if err != nil || event.Method != contract.EventMethodNetworkChanged || event.NetworkChanged == nil || event.NetworkChanged.Revision != 8 {
		t.Fatalf("missing network event after bootstrap: %s / %v", event.Method, err)
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	waitForSignal(t, subscriberDone, "service subscription cleanup")
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected user data: %v (%v)", entries, err)
	}
}

func TestServiceCannotUseUserRuntimePaths(t *testing.T) {
	for _, paths := range []defaultPaths{
		{},
		{credentialLayout: &layout.Layout{}, runtimeInfo: filepath.Join(t.TempDir(), "runtime.json")},
		{credentialLayout: &layout.Layout{}, portable: true},
	} {
		paths.profiles, paths.configurations = t.TempDir(), filepath.Join(t.TempDir(), layout.ConfigurationsFileName)
		store := newInMemoryStore()
		_, err := composeObjectGraphWithLaunchOptions(t.Context(), store, paths, testHostInfo(), newFakeObserver(), newFakeHostRunner().run, "token", "version", "build", discardLogger(), launchcontract.WindowsService(), nil)
		if err == nil || len(store.opened) != 0 {
			t.Fatal("service touched a user store")
		}
	}
}
