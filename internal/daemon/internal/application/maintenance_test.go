package application

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/background/maintenance"
	"sidravia/internal/ipc/contract"
)

func TestApplicationMaintenanceBlocksMutationsAndRestoresOnAbort(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	live := true
	closed := 0
	options := launchcontract.Options{Mode: launchcontract.ModeDesktop, DesktopOwnerPID: 123}
	dispatcher := newIPCDispatcher(setup.application, "version", "build", options, func(uint32) (func() bool, func(), error) {
		return func() bool { return live }, func() { closed++ }, nil
	})
	invoke := func(method string, value any) (maintenance.View, *contract.Error) {
		t.Helper()
		payload, _ := json.Marshal(value)
		b, e := dispatcher.handle(context.Background(), method, payload)
		var v maintenance.View
		if e == nil {
			json.Unmarshal(b, &v)
		}
		return v, e
	}
	id := "0123456789abcdef0123456789abcdef"
	no := false
	yes := true
	view, e := invoke(contract.MethodUpdatePrepare, contract.UpdatePreparePayload{OperationID: id, CoordinatorPID: 1, Interactive: &no})
	if e != nil || view.Phase != "requested" || !setup.application.maintenanceActive.Load() {
		t.Fatalf("%+v %+v", view, e)
	}
	if _, e = invoke(contract.MethodConfigurationRemove, map[string]string{"configurationId": "configuration-1"}); e == nil || e.Code != contract.ErrorCodeMaintenance {
		t.Fatal("mutation passed preparation")
	}
	if _, e = invoke(contract.MethodDaemonStop, struct{}{}); e == nil {
		t.Fatal("stop before commit")
	}
	if _, e = invoke(contract.MethodUpdateCommit, contract.UpdateOperationPayload{OperationID: id}); e == nil {
		t.Fatal("GUI approval bypassed")
	}
	if _, e = invoke(contract.MethodUpdateAcknowledge, contract.UpdateAcknowledgePayload{OperationID: id, Accepted: &yes, Visible: &no}); e != nil {
		t.Fatal(e)
	}
	if _, e = invoke(contract.MethodUpdateAbort, contract.UpdateOperationPayload{OperationID: id}); e != nil || closed != 1 || setup.application.maintenanceActive.Load() {
		t.Fatal("not thawed")
	}
	if _, e = invoke(contract.MethodConfigurationRemove, struct{}{}); e == nil || e.Code != contract.ErrorCodeInvalidArgument {
		t.Fatal("not restored")
	}
	// The session/configuration remain untouched by preparation and cancellation.
	configs, err := setup.catalog.List(context.Background())
	if err != nil || len(configs) != 1 {
		t.Fatal("configuration changed")
	}
	invoke(contract.MethodUpdatePrepare, contract.UpdatePreparePayload{OperationID: id, CoordinatorPID: 1, Interactive: &no})
	live = false
	view, e = invoke(contract.MethodUpdateStatus, struct{}{})
	if e != nil || view.Phase != "idle" || closed != 2 || setup.application.maintenanceActive.Load() {
		t.Fatal("coordinator death did not thaw")
	}
}

func TestRecoveryIntentIsOnceAndUserMutationWins(t *testing.T) {
	for _, newChoice := range []bool{false, true} {
		setup := newApplicationTestSetup(t)
		handler := newIPCDispatcher(setup.application, "version", "build", launchcontract.Options{Mode: launchcontract.ModeHeadless, SkipAutoLogin: true}, nil).handle
		if newChoice {
			if _, ipcErr := handler(context.Background(), contract.MethodSessionStopConfiguration, json.RawMessage(`{"configurationId":"configuration-1"}`)); ipcErr != nil {
				t.Fatal(ipcErr)
			}
		}
		data, _ := json.Marshal(contract.UpdateResumePayload{OperationID: "0123456789abcdef0123456789abcdef", ConfigurationID: "configuration-1"})
		_, err := handler(context.Background(), contract.MethodUpdateResume, data)
		if newChoice && err == nil || !newChoice && err != nil {
			t.Fatalf("new choice %v: %v", newChoice, err)
		}
		_, err = handler(context.Background(), contract.MethodUpdateResume, data)
		if err == nil || err.Code != contract.ErrorCodeMaintenance {
			t.Fatal("replayed old intent")
		}
		setup.cleanup()
	}
}

func TestRecoveryConsumesIntentBeforeFailedStart(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	handler := newIPCDispatcher(setup.application, "version", "build", launchcontract.Options{
		Mode: launchcontract.ModeHeadless, SkipAutoLogin: true,
	}, nil).handle
	const operation = "0123456789abcdef0123456789abcdef"
	invoke := func(configID string) *contract.Error {
		data, err := json.Marshal(contract.UpdateResumePayload{OperationID: operation, ConfigurationID: configID})
		if err != nil {
			t.Fatal(err)
		}
		_, publicErr := handler(context.Background(), contract.MethodUpdateResume, data)
		return publicErr
	}
	if err := invoke("missing"); err == nil || err.Code == contract.ErrorCodeMaintenance {
		t.Fatalf("first request did not reach configuration start: %v", err)
	}
	if err := invoke("configuration-1"); err == nil || err.Code != contract.ErrorCodeMaintenance {
		t.Fatalf("failed start left restore permission available: %v", err)
	}
}

func TestMaintenanceRejectsMalformedMutationAfterConcurrentPrepare(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	opening := make(chan struct{})
	allowOpen := make(chan struct{})
	dispatcher := newIPCDispatcher(setup.application, "version", "build", launchcontract.Headless(),
		func(uint32) (func() bool, func(), error) {
			close(opening)
			<-allowOpen
			return func() bool { return true }, func() {}, nil
		})
	defer dispatcher.close()
	prepared := make(chan *contract.Error, 1)
	go func() {
		_, err := dispatcher.handle(context.Background(), contract.MethodUpdatePrepare,
			json.RawMessage(`{"operationId":"0123456789abcdef0123456789abcdef","coordinatorPid":1,"interactive":false}`))
		prepared <- err
	}()
	<-opening
	mutation := make(chan *contract.Error, 1)
	go func() {
		_, err := dispatcher.handle(context.Background(), contract.MethodConfigurationUpdate, json.RawMessage(`{}`))
		mutation <- err
	}()
	close(allowOpen)
	if err := <-prepared; err != nil {
		t.Fatal(err)
	}
	if err := <-mutation; err == nil || err.Code != contract.ErrorCodeMaintenance {
		t.Fatalf("mutation was decoded before maintenance admission: %v", err)
	}
}

func TestAdvancedMaintenancePreservesSavedIntentAndAllowsPartialRecovery(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	app := setup.application
	app.multiSession = true
	options := launchcontract.Headless()
	options.SessionMode = contract.SessionMulti
	options.SkipAutoLogin = true
	dispatch := func() *ipcDispatcher {
		return newIPCDispatcher(app, "version", "build", options, func(uint32) (func() bool, func(), error) {
			return func() bool { return true }, func() {}, nil
		})
	}
	running := dispatch()
	defer running.close()
	const operation = "0123456789abcdef0123456789abcdef"
	call := func(d *ipcDispatcher, method string, value any) (json.RawMessage, *contract.Error) {
		t.Helper()
		payload, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return d.handle(t.Context(), method, payload)
	}
	if _, ipcErr := call(running, contract.MethodSessionStartConfiguration, contract.ConfigurationIDPayload{ConfigurationID: "configuration-1"}); ipcErr != nil {
		t.Fatal(ipcErr)
	}
	interactive := true
	raw, ipcErr := call(running, contract.MethodUpdatePrepare, contract.UpdatePreparePayload{
		OperationID: operation, CoordinatorPID: 1, Interactive: &interactive,
	})
	var view maintenance.View
	if err := json.Unmarshal(raw, &view); ipcErr != nil || err != nil || view.Phase != "prepared" ||
		view.Intent.SessionMode != contract.SessionMulti || !slices.Equal(view.Intent.ConfigurationIDs, []string{"configuration-1"}) {
		t.Fatalf("prepare: %+v %s %v", view, raw, ipcErr)
	}
	if _, ipcErr := call(running, contract.MethodSessionStopConfiguration, contract.ConfigurationIDPayload{ConfigurationID: "configuration-1"}); ipcErr == nil || ipcErr.Code != contract.ErrorCodeMaintenance {
		t.Fatalf("stop crossed the freeze: %+v", ipcErr)
	}
	if _, ipcErr := call(running, contract.MethodUpdateAbort, contract.UpdateOperationPayload{OperationID: operation}); ipcErr != nil {
		t.Fatal(ipcErr)
	}
	recovery := dispatch()
	defer recovery.close()
	input := contract.UpdateResumePayload{OperationID: operation, ConfigurationIDs: []string{"missing", "configuration-1"}}
	raw, ipcErr = call(recovery, contract.MethodUpdateResume, input)
	var result contract.UpdateSessionRecoveryResult
	if err := json.Unmarshal(raw, &result); ipcErr != nil || err != nil || len(result.Sessions) != 2 {
		t.Fatalf("resume: %s %+v", raw, ipcErr)
	}
	if result.Sessions[0].ConfigurationID != "missing" || result.Sessions[0].ErrorCode == "" ||
		result.Sessions[1].ConfigurationID != "configuration-1" || result.Sessions[1].ErrorCode != "" || result.Sessions[1].SessionID == "" {
		t.Fatalf("partial recovery: %+v", result.Sessions)
	}
	if _, ipcErr := call(recovery, contract.MethodUpdateResume, input); ipcErr == nil || ipcErr.Code != contract.ErrorCodeMaintenance {
		t.Fatalf("replay was accepted: %+v", ipcErr)
	}
}

func TestAdvancedPendingRecoveryYieldsToStopOfAbsentConfiguration(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	app := setup.application
	app.multiSession = true
	if _, err := app.catalog.Create(t.Context(), appTestConfiguration("other"), "fictional", false); err != nil {
		t.Fatal(err)
	}
	options := launchcontract.Headless()
	options.SessionMode = contract.SessionMulti
	options.SkipAutoLogin = true
	handler := newIPCDispatcher(app, "version", "build", options, nil)
	defer handler.close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	_, release, err := app.lockTarget(ctx, "other", "", manageTarget)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if release != nil {
			release()
		}
	}()
	resumed := make(chan json.RawMessage, 1)
	go func() {
		raw, _ := handler.handle(ctx, contract.MethodUpdateResume, json.RawMessage(`{"operationId":"0123456789abcdef0123456789abcdef","configurationIds":["configuration-1","other"]}`))
		resumed <- raw
	}()
	waitForQueue := func(length int) {
		t.Helper()
		for {
			app.targetMu.Lock()
			queued := len(app.operations["other"]) >= length
			app.targetMu.Unlock()
			if queued {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal("expected operation did not enter the target lane")
			case <-time.After(time.Millisecond):
			}
		}
	}
	waitForQueue(2)
	if _, ipcErr := handler.handle(ctx, contract.MethodSessionList, json.RawMessage(`{}`)); ipcErr != nil {
		t.Fatal(ipcErr)
	}
	stopped := make(chan *contract.Error, 1)
	go func() {
		_, ipcErr := handler.handle(ctx, contract.MethodSessionStopConfiguration, json.RawMessage(`{"configurationId":"other"}`))
		stopped <- ipcErr
	}()
	select {
	case raw := <-resumed:
		var value contract.UpdateSessionRecoveryResult
		if err := json.Unmarshal(raw, &value); err != nil || len(value.Sessions) != 2 ||
			value.Sessions[0].SessionID == "" || value.Sessions[1].ErrorCode != contract.ErrorCodeRecoverySuperseded {
			t.Fatalf("unexpected recovery: %s (%v)", raw, err)
		}
	case <-ctx.Done():
		t.Fatal("recovery was not cancelled before the target lane was released")
	}
	release()
	release = nil
	if ipcErr := <-stopped; ipcErr != nil {
		t.Fatal(ipcErr)
	}
}

func TestMaintenanceAllowsTemporaryAuthenticationWithoutRecordingIt(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	app := setup.application
	dispatcher := newIPCDispatcher(app, "version", "build", launchcontract.Headless(),
		func(uint32) (func() bool, func(), error) { return func() bool { return true }, func() {}, nil })
	defer dispatcher.close()
	if _, ipcErr := dispatcher.handle(t.Context(), contract.MethodSessionStartOneShot, validStartPayload()); ipcErr != nil {
		t.Fatal(ipcErr)
	}
	raw, ipcErr := dispatcher.handle(t.Context(), contract.MethodUpdatePrepare,
		json.RawMessage(`{"operationId":"0123456789abcdef0123456789abcdef","coordinatorPid":1,"interactive":true}`))
	var view maintenance.View
	if err := json.Unmarshal(raw, &view); ipcErr != nil || err != nil || view.Phase != "prepared" ||
		view.Intent.InterruptedOneShot != 1 || view.Intent.Maintain || view.Intent.ConfigurationID != "" {
		t.Fatalf("prepare: %+v %s %v", view, raw, ipcErr)
	}
}

func TestRejectedRequestsLeavePendingRecoveryIntact(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "advanced"}[advanced], func(t *testing.T) {
			setup := newApplicationTestSetup(t)
			defer setup.cleanup()
			app := setup.application
			app.multiSession = advanced
			options := launchcontract.Headless()
			options.SkipAutoLogin = true
			resume := contract.UpdateResumePayload{OperationID: "0123456789abcdef0123456789abcdef", ConfigurationID: "configuration-1"}
			if advanced {
				options.SessionMode = contract.SessionMulti
				resume.ConfigurationID, resume.ConfigurationIDs = "", []string{"configuration-1"}
			}
			dispatcher := newIPCDispatcher(app, "version", "build", options, nil)
			defer dispatcher.close()
			for _, input := range []struct{ method, body, code string }{
				{"unauthorized.mutation", "{}", contract.ErrorCodeUnknownMethod},
				{contract.MethodSessionStartConfiguration, `{"configurationId":"configuration-1","extra":true}`, contract.ErrorCodeInvalidArgument},
				{contract.MethodSessionStopConfiguration, `{"configurationId":"configuration-1","extra":true}`, contract.ErrorCodeInvalidArgument},
				{contract.MethodConfigurationSetPassword, `{"configurationId":"configuration-1"}`, contract.ErrorCodeInvalidArgument},
				{contract.MethodDaemonStop, `{"extra":true}`, contract.ErrorCodeInvalidArgument},
				{contract.MethodSessionStartConfiguration, `{"configurationId":"configuration-1","expectedVersion":"stale"}`, contract.ErrorCodeConfigurationVersionConflict},
				{contract.MethodConfigurationUpdate, `{"configurationId":"configuration-1","expectedVersion":"stale","autoLogin":false}`, contract.ErrorCodeConfigurationVersionConflict},
				{contract.MethodConfigurationUpdate, `{"configurationId":"configuration-1","expectedVersion":"stale","displayName":"new"}`, contract.ErrorCodeConfigurationVersionConflict},
				{contract.MethodConfigurationRemove, `{"configurationId":"configuration-1","expectedVersion":"stale"}`, contract.ErrorCodeConfigurationVersionConflict},
				{contract.MethodSessionRemove, `{"sessionId":"not-found"}`, contract.ErrorCodeSessionNotFound},
			} {
				_, ipcErr := dispatcher.handle(t.Context(), input.method, json.RawMessage(input.body))
				if ipcErr == nil || ipcErr.Code != input.code {
					t.Fatalf("%s: %v", input.method, ipcErr)
				}
			}
			body, err := json.Marshal(resume)
			if err != nil {
				t.Fatal(err)
			}
			raw, ipcErr := dispatcher.handle(t.Context(), contract.MethodUpdateResume, body)
			if ipcErr != nil {
				t.Fatal(ipcErr)
			}
			if advanced {
				var result contract.UpdateSessionRecoveryResult
				if err := json.Unmarshal(raw, &result); err != nil || len(result.Sessions) != 1 || result.Sessions[0].SessionID == "" {
					t.Fatalf("rejected request superseded valid recovery: %s (%v)", raw, err)
				}
			} else if result, err := contract.DecodeSessionStartResult(raw); err != nil || result.Session.ConfigurationID != "configuration-1" {
				t.Fatalf("ordinary recovery: %s (%v)", raw, err)
			}
		})
	}
}

func TestOrdinaryHeadlessTemporaryConsentPrecedesCommit(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	dispatcher := newIPCDispatcher(setup.application, "version", "build", launchcontract.Headless(),
		func(uint32) (func() bool, func(), error) { return func() bool { return true }, func() {}, nil })
	defer dispatcher.close()

	const operation = "0123456789abcdef0123456789abcdef"
	step := func(method, body string, phase string, interrupted int) {
		t.Helper()
		raw, ipcErr := dispatcher.handle(t.Context(), method, json.RawMessage(body))
		var view maintenance.View
		if err := json.Unmarshal(raw, &view); ipcErr != nil || err != nil || view.Phase != phase ||
			view.Intent.InterruptedOneShot != interrupted || view.Intent.Visible || view.Intent.Maintain {
			t.Fatalf("%s: %s (decode %v, IPC %v)", method, raw, err, ipcErr)
		}
	}
	prepare := `{"operationId":"` + operation + `","coordinatorPid":1,"interactive":true,"confirmTemporary":true}`
	id := `{"operationId":"` + operation + `"}`
	step(contract.MethodUpdatePrepare, prepare, "prepared", 0)
	step(contract.MethodUpdateAbort, id, "idle", 0)
	if _, ipcErr := dispatcher.handle(t.Context(), contract.MethodSessionStartOneShot, validStartPayload()); ipcErr != nil {
		t.Fatal(ipcErr)
	}
	step(contract.MethodUpdatePrepare, prepare, "requested", 1)
	if _, ipcErr := dispatcher.handle(t.Context(), contract.MethodUpdateCommit, json.RawMessage(id)); ipcErr == nil {
		t.Fatal("commit crossed the required pre-commit consent")
	}
	step(contract.MethodUpdateAcknowledge, `{"operationId":"`+operation+`","accepted":false,"visible":true}`, "rejected", 1)
	step(contract.MethodUpdateAbort, id, "idle", 0)
	step(contract.MethodUpdatePrepare, prepare, "requested", 1)
	step(contract.MethodUpdateAcknowledge, `{"operationId":"`+operation+`","accepted":true,"visible":true}`, "prepared", 1)
	step(contract.MethodUpdateCommit, id, "committed", 1)
}

func TestCommittedConfigurationWriteSupersedesPendingRecovery(t *testing.T) {
	for _, advanced := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "advanced"}[advanced], func(t *testing.T) {
			setup := newApplicationTestSetup(t)
			defer setup.cleanup()
			app := setup.application
			app.multiSession = advanced
			options := launchcontract.Headless()
			options.SkipAutoLogin = true
			resume := `{"operationId":"0123456789abcdef0123456789abcdef","configurationId":"configuration-1"}`
			if advanced {
				options.SessionMode = contract.SessionMulti
				resume = `{"operationId":"0123456789abcdef0123456789abcdef","configurationIds":["configuration-1"]}`
			}
			dispatcher := newIPCDispatcher(app, "version", "build", options, nil)
			defer dispatcher.close()
			version, err := app.catalog.Version(t.Context(), "configuration-1")
			if err != nil {
				t.Fatal(err)
			}
			patch := `{"configurationId":"configuration-1","expectedVersion":"` + version + `","displayName":"renamed"}`
			if _, ipcErr := dispatcher.handle(t.Context(), contract.MethodConfigurationUpdate, json.RawMessage(patch)); ipcErr != nil {
				t.Fatal(ipcErr)
			}
			raw, ipcErr := dispatcher.handle(t.Context(), contract.MethodUpdateResume, json.RawMessage(resume))
			if advanced {
				var result contract.UpdateSessionRecoveryResult
				if err := json.Unmarshal(raw, &result); ipcErr != nil || err != nil ||
					len(result.Sessions) != 1 || result.Sessions[0].ErrorCode != contract.ErrorCodeRecoverySuperseded {
					t.Fatalf("advanced recovery: %s (decode %v, IPC %v)", raw, err, ipcErr)
				}
			} else if ipcErr == nil || ipcErr.Code != contract.ErrorCodeMaintenance {
				t.Fatalf("ordinary recovery: %s (IPC %v)", raw, ipcErr)
			}
		})
	}
}

func TestWindowsServiceRestrictsMaintenanceAndUnreviewedMethods(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	handler := testIPCHandler(t, setup.application, "version", "build", launchcontract.WindowsService())
	version := currentConfigurationVersion(t, setup.catalog, "configuration-1")
	const oneShot = `{"displayName":"fixture","institutionProfileId":"jlu","username":"synthetic","password":"synthetic","networkBindingPolicy":{"mode":"automatically_select_latest_available"}}`
	if _, err := contract.DecodeSessionStartOneShotPayload([]byte(oneShot)); err != nil {
		t.Fatalf("fixture must be a valid one-shot request: %v", err)
	}
	for _, request := range []struct {
		method  string
		payload string
	}{
		{contract.MethodDaemonStop, `{}`},
		{contract.MethodUpdatePrepare, `{}`},
		{contract.MethodUpdateCommit, `{}`},
		{contract.MethodUpdateResume, `{}`},
		{contract.MethodUpdateAcknowledge, `{}`},
		{contract.MethodUpdateAbort, `{}`},
		{contract.MethodSessionStartOneShot, oneShot},
		{contract.MethodDiagnosticsExport, `{}`},
		{"future.mutation", `{}`},
	} {
		_, err := handler(t.Context(), request.method, json.RawMessage(request.payload))
		if err == nil || err.Code != contract.ErrorCodeMaintenance {
			t.Errorf("%s: %v", request.method, err)
		}
	}
	if after := currentConfigurationVersion(t, setup.catalog, "configuration-1"); after != version {
		t.Fatal("denied service request changed the configuration")
	}
	rawProfiles, profileErr := handler(t.Context(), contract.MethodProfileList, json.RawMessage(`{}`))
	if profileErr != nil {
		t.Fatal(profileErr)
	}
	profiles, decodeErr := contract.DecodeProfileListResult(rawProfiles)
	if decodeErr != nil || len(profiles.Profiles) != 1 || profiles.Profiles[0].InstitutionProfileID != "profile-1" {
		t.Fatalf("unexpected profiles: %v, %v", profiles, decodeErr)
	}
	for _, method := range []string{contract.MethodUpdateStatus, contract.MethodDaemonStatus, contract.MethodDaemonIssues, contract.MethodProfileList} {
		if _, err := handler(t.Context(), method, json.RawMessage(`{"extra":true}`)); err == nil || err.Code != contract.ErrorCodeInvalidArgument {
			t.Errorf("unexpected payload accepted by %s: %v", method, err)
		}
	}
	status, statusErr := handler(t.Context(), contract.MethodDaemonStatus, json.RawMessage("{}"))
	var daemon contract.StatusResult
	if statusErr != nil || json.Unmarshal(status, &daemon) != nil ||
		daemon.Mode != contract.DaemonModeWindowsService || daemon.DesktopOwnerPID != nil {
		t.Fatalf("SCM probe did not report an independent managed daemon: %s, %v", status, statusErr)
	}
	if _, err := handler(t.Context(), contract.MethodUpdateStatus, json.RawMessage("{}")); err != nil {
		t.Errorf("%s: %v", contract.MethodUpdateStatus, err)
	}
}

func TestRecoveryLockedWalletAllowsManualStartButNotReplay(t *testing.T) {
	wallet := &automaticLoginTestWallet{change: make(chan struct{})}
	setup := newApplicationTestSetupWithWallet(t, wallet)
	defer setup.cleanup()
	ctx := t.Context()
	options := launchcontract.Headless()
	options.SkipAutoLogin = true
	dispatcher := newIPCDispatcher(setup.application, "version", "build", options, nil)
	defer dispatcher.close()
	const resume = `{"operationId":"0123456789abcdef0123456789abcdef","configurationId":"configuration-1"}`
	const manual = `{"configurationId":"configuration-1"}`
	wallet.locked.Store(true)
	if _, err := dispatcher.handle(ctx, contract.MethodUpdateResume, json.RawMessage(resume)); err == nil || err.Code != "credential_locked" {
		t.Fatalf("locked wallet did not interrupt recovery: %v", err)
	}
	if err := wallet.Unlock(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := dispatcher.handle(ctx, contract.MethodUpdateResume, json.RawMessage(resume)); err == nil || err.Code != contract.ErrorCodeMaintenance {
		t.Fatalf("replayed recovery after unlock: %v", err)
	}
	raw, ipcErr := dispatcher.handle(ctx, contract.MethodSessionStartConfiguration, json.RawMessage(manual))
	if ipcErr != nil {
		t.Fatal(ipcErr)
	}
	started, err := contract.DecodeSessionStartResult(raw)
	if err != nil || started.Session.ConfigurationID != "configuration-1" || started.Session.AuthenticationSessionID == "" {
		t.Fatalf("manual start did not restore requested configuration: %v", err)
	}
}
