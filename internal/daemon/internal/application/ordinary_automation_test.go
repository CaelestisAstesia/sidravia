package application

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/connection/auth/protocol"
	"sidravia/internal/connection/configstore"
	"sidravia/internal/daemon/internal/session"
	"sidravia/internal/daemon/internal/supervisor"
	"sidravia/internal/ipc/contract"
)

func TestOrdinaryAutomationChangesTheCurrentRetryAndNextLaunchIndependently(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	ctx := t.Context()
	factory := &reconnectTestFactory{
		appTestProtocolFactory: appTestProtocolFactory{id: "drcom"},
		runs:                   make(chan *reconnectTestRun, 4),
	}
	registry, err := protocol.NewAuthenticationProtocolRegistry(factory)
	if err != nil {
		t.Fatal(err)
	}
	app := setup.application
	app.authenticationResolver.protocols = registry
	scheduler := reconnectTestScheduler{scheduled: make(chan func(), 4)}
	if err := setup.supervisor.Close(); err != nil {
		t.Fatal(err)
	}
	setup.supervisor.Wait()
	setup.supervisor = supervisor.New(supervisor.Dependencies{
		Now:            func() time.Time { return time.Unix(100, 0) },
		RetryPolicy:    reconnectTestRetryPolicy{},
		RetryScheduler: scheduler,
	})
	app.supervisor = setup.supervisor
	if _, err := setup.catalog.Create(ctx, appTestConfiguration("configuration-2"), "second-synthetic", false); err != nil {
		t.Fatal(err)
	}
	dispatcher := newIPCDispatcher(app, "test", "test", launchcontract.Options{Mode: launchcontract.ModeHeadless}, nil)
	update := func(payload contract.OrdinaryAutomationUpdatePayload) {
		t.Helper()
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		if _, failure := dispatcher.handle(ctx, contract.MethodOrdinaryAutomationUpdate, data); failure != nil {
			t.Fatal(failure)
		}
	}
	on, off := true, false
	update(contract.OrdinaryAutomationUpdatePayload{AutoReconnect: &on})
	if err := app.ApplySystemNetworkSnapshot(ctx, appTestNetworkSnapshot(t, 1)); err != nil {
		t.Fatal(err)
	}
	first, err := app.StartConfigurationAuthentication(ctx, "configuration-1")
	if err != nil {
		t.Fatal(err)
	}
	run := receiveAutomationEvent(t, factory.runs)
	target := "configuration-2"
	version, err := setup.catalog.Version(ctx, "configuration-2")
	if err != nil {
		t.Fatal(err)
	}
	update(contract.OrdinaryAutomationUpdatePayload{
		SelectedConfigurationID: &target, ExpectedVersion: version, AutoLogin: &on,
	})
	sessions, err := app.ListSessions(ctx)
	if err != nil || len(sessions) != 1 || sessions[0].AuthenticationSessionID != first.SessionID {
		t.Fatalf("selection changed the active session: %+v, %v", sessions, err)
	}
	run.failure <- &protocol.AuthenticationProtocolRunFailure{
		Code: "network_timeout", HandlingRecommendation: protocol.RetryAfterStandardDelay,
	}
	retry := receiveAutomationEvent(t, scheduler.scheduled)
	update(contract.OrdinaryAutomationUpdatePayload{AutoReconnect: &off})
	retry()
	waitForApplicationSessionState(t, app, first.SessionID, session.BlockedByError)

	if _, err := app.StopSession(ctx, first.SessionID); err != nil {
		t.Fatal(err)
	}
	waitForApplicationSessionState(t, app, first.SessionID, session.Suspended)
	update(contract.OrdinaryAutomationUpdatePayload{AutoReconnect: &on})
	if got, err := app.GetSession(ctx, first.SessionID); err != nil || got.State != session.Suspended {
		t.Fatalf("preference write restored an actively stopped session: %+v, %v", got, err)
	}
	intent, err := app.captureAutomaticLogin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&Runtime{application: app, startupLogin: intent}).PerformAutomaticLogin(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if app.sessionsByConfig["configuration-2"] == "" {
		t.Fatal("ordinary startup did not use the new target")
	}
}

func TestAdvancedModeRejectsOrdinaryAutomationAndKeepsItsReconnectPolicy(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	app := setup.application
	app.multiSession = true
	ctx := context.Background()
	dispatcher := newIPCDispatcher(app, "test", "test", launchcontract.Options{SessionMode: contract.SessionMulti}, nil)
	defer dispatcher.cancelMemberOperations()
	for _, method := range []string{contract.MethodOrdinaryAutomationGet, contract.MethodOrdinaryAutomationUpdate} {
		if _, failure := dispatcher.handle(ctx, method, json.RawMessage(`{}`)); failure == nil || failure.Code != contract.ErrorCodeUnknownMethod {
			t.Fatalf("advanced daemon accepted %s: %+v", method, failure)
		}
	}
	on := true
	if _, err := setup.catalog.UpdateOrdinaryAutomation(ctx, configstore.OrdinaryAutomationUpdate{AutoReconnect: &on}, false); err != nil {
		t.Fatal(err)
	}
	definition := session.RuntimeDefinition{AutoReconnect: false}
	app.setOrdinaryReconnectPolicy(&definition)
	if definition.AutoReconnect || definition.OrdinaryAutoReconnect != nil {
		t.Fatal("global policy changed the advanced session definition")
	}
}

func receiveAutomationEvent[T any](t *testing.T, events <-chan T) T {
	t.Helper()
	select {
	case value := <-events:
		return value
	case <-time.After(time.Second):
		t.Fatal("expected a session event")
		var empty T
		return empty
	}
}

func TestAutomaticLoginIntentDoesNotReviveAfterGlobalSettingsChange(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	ctx := t.Context()
	app := setup.application
	catalog := setup.catalog
	on, off := true, false
	update := func(input configstore.OrdinaryAutomationUpdate) {
		t.Helper()
		if _, err := catalog.UpdateOrdinaryAutomation(ctx, input, false); err != nil {
			t.Fatal(err)
		}
	}
	update(configstore.OrdinaryAutomationUpdate{AutoLogin: &on})
	startup, err := app.captureAutomaticLogin(ctx)
	if err != nil || startup == nil {
		t.Fatalf("capture = %+v, %v", startup, err)
	}
	update(configstore.OrdinaryAutomationUpdate{AutoReconnect: &off})
	if _, revision := catalog.AutomaticLoginTarget(); revision != startup.policyRevision {
		t.Fatal("unrelated reconnect setting canceled the login intent")
	}
	update(configstore.OrdinaryAutomationUpdate{AutoLogin: &off})
	update(configstore.OrdinaryAutomationUpdate{AutoLogin: &on})
	if err := (&Runtime{application: app, startupLogin: startup}).PerformAutomaticLogin(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if sessions, err := app.ListSessions(ctx); err != nil || len(sessions) != 0 {
		t.Fatalf("old startup intent started a session: %d, %v", len(sessions), err)
	}
}

func TestConfigurationRemoveUsesDaemonModeToAdvanceOrdinaryTarget(t *testing.T) {
	for _, multi := range []bool{false, true} {
		name := "ordinary CTL payload"
		if multi {
			name = "advanced caller even with GUI option"
		}
		t.Run(name, func(t *testing.T) {
			setup := newApplicationTestSetup(t)
			defer setup.cleanup()
			ctx := t.Context()
			app := setup.application
			app.multiSession = multi
			if _, err := setup.catalog.Create(ctx, appTestConfiguration("configuration-2"), "second-synthetic", false); err != nil {
				t.Fatal(err)
			}
			on := true
			if _, err := setup.catalog.UpdateOrdinaryAutomation(ctx, configstore.OrdinaryAutomationUpdate{AutoLogin: &on}, false); err != nil {
				t.Fatal(err)
			}
			mode := launchcontract.Options{Mode: launchcontract.ModeHeadless}
			if multi {
				mode.SessionMode = contract.SessionMulti
			}
			dispatcher := newIPCDispatcher(app, "test", "test", mode, nil)
			defer dispatcher.cancelMemberOperations()
			req, err := json.Marshal(contract.ConfigurationRemovePayload{
				ConfigurationID:       "configuration-1",
				ExpectedVersion:       currentConfigurationVersion(t, setup.catalog, "configuration-1"),
				KeepOrdinarySelection: multi,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, failure := dispatcher.handle(ctx, contract.MethodConfigurationRemove, req); failure != nil {
				t.Fatal(failure)
			}
			want := "configuration-2"
			if multi {
				want = ""
			}
			if got := setup.catalog.OrdinaryAutomation(); string(got.SelectedConfigurationID) != want || !got.AutoLogin {
				t.Fatalf("automation = %+v, want target %q and auto-login enabled", got, want)
			}
			if sessions, err := app.ListSessions(ctx); err != nil || len(sessions) != 0 {
				t.Fatalf("deletion started an authentication session: %d, %v", len(sessions), err)
			}
		})
	}
}
