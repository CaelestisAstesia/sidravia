package application

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	launchcontract "sidravia/internal/background/launch"
	connectionconfig "sidravia/internal/connection/config"
	config "sidravia/internal/connection/configstore"
	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/daemon/internal/session"
	"sidravia/internal/document"
	"sidravia/internal/ipc/contract"
)

func TestPerformAutomaticLoginNoConfigurationReturnsNil(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	ctx := context.Background()
	if _, _, err := setup.application.attemptAutomaticLogin(ctx, nil); err != nil {
		t.Fatalf("PerformAutomaticLogin() error = %v", err)
	}
	if sessions, err := setup.application.ListSessions(ctx); err != nil || len(sessions) != 0 {
		t.Fatal("no automatic configuration must not create a Session")
	}
}

func TestPerformAutomaticLoginStartsAutoLoginConfiguration(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	ctx := context.Background()
	enable := true
	if _, err := setup.application.UpdateConfiguration(ctx, "configuration-1", config.Update{Patch: connectionconfig.Patch{AutoLogin: &enable}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := setup.application.attemptAutomaticLogin(ctx, nil); err != nil {
		t.Fatalf("PerformAutomaticLogin() error = %v", err)
	}
	setup.application.sessionIndexMu.Lock()
	sessionID := setup.application.sessionsByConfig["configuration-1"]
	setup.application.sessionIndexMu.Unlock()
	if sessionID == "" {
		t.Fatal("auto-login did not start a Session")
	}
}

func TestPerformAutomaticLoginFailureReturnsSafeError(t *testing.T) {
	setup := newApplicationTestSetup(t)
	ctx := context.Background()
	enable := true
	if _, err := setup.application.UpdateConfiguration(ctx, "configuration-1", config.Update{Patch: connectionconfig.Patch{AutoLogin: &enable}}); err != nil {
		t.Fatal(err)
	}
	if err := setup.supervisor.Close(); err != nil {
		t.Fatal(err)
	}
	setup.supervisor.Wait()
	_, _, err := setup.application.attemptAutomaticLogin(ctx, nil)
	if err == nil {
		t.Fatal("PerformAutomaticLogin() unexpectedly succeeded")
	}
	if err.Error() != "automatic_login_failed" {
		t.Fatalf("error = %q, want %q", err.Error(), "automatic_login_failed")
	}
	var failure *automaticLoginFailure
	if !errors.As(err, &failure) || failure.Unwrap() == nil || failure.Unwrap().Error() != "supervisor is closed" {
		t.Fatal("automatic login lost closed supervisor cause")
	}
}

// automaticSelectionContext pauses catalog selection without a production hook.
// The edit's validation callback reports whether it passed the app operation gate.
type automaticSelectionContext struct {
	context.Context
	calls   atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (c *automaticSelectionContext) Err() error {
	if c.calls.Add(1) == 2 {
		close(c.entered)
		select {
		case <-c.release:
		case <-c.Context.Done():
		}
	}
	return c.Context.Err()
}

type editAdmissionContext struct {
	context.Context
	once    sync.Once
	entered chan struct{}
}

func (c *editAdmissionContext) Err() error {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Err()
}
func TestAutomaticLoginSerializesSelection(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	enable := true
	if _, e := setup.application.UpdateConfiguration(ctx, "configuration-1", config.Update{Patch: connectionconfig.Patch{AutoLogin: &enable}}); e != nil {
		t.Fatal(e)
	}
	autoctx := &automaticSelectionContext{Context: ctx, entered: make(chan struct{}), release: make(chan struct{})}
	autodone := make(chan error, 1)
	go func() {
		_, _, err := setup.application.attemptAutomaticLogin(autoctx, nil)
		autodone <- err
	}()
	select {
	case <-autoctx.entered:
	case <-ctx.Done():
		t.Fatal("automatic selection did not begin")
	}
	editctx := &editAdmissionContext{Context: ctx, entered: make(chan struct{})}
	editdone := make(chan error, 1)
	disable, user, password := false, "new-user", "new-password"
	go func() {
		_, e := setup.application.UpdateConfiguration(editctx, "configuration-1", config.Update{Patch: connectionconfig.Patch{AutoLogin: &disable, Username: &user}, Password: &password})
		editdone <- e
	}()
	crossed := false
	select {
	case <-editctx.entered:
		crossed = true
	case <-time.After(100 * time.Millisecond):
	}
	close(autoctx.release)
	if e := <-autodone; e != nil {
		t.Fatal(e)
	}
	if e := <-editdone; e != nil {
		t.Fatal(e)
	}
	sessions, e := setup.application.ListSessions(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if crossed {
		t.Error("edit entered while automatic selection was in progress")
	}
	if len(sessions) != 0 {
		t.Fatal("disabled configuration retained automatic Session after credential edit")
	}
	_, cred, e := setup.catalog.Resolve(ctx, "configuration-1")
	if e != nil || cred.Username != user || cred.Password != password {
		t.Fatal("edit did not commit current credentials")
	}
}
func TestAutomaticLoginUsesCommittedChoice(t *testing.T) {
	setup := newApplicationTestSetup(t)
	defer setup.cleanup()
	ctx := context.Background()
	on, off := true, false
	if _, e := setup.application.UpdateConfiguration(ctx, "configuration-1", config.Update{Patch: connectionconfig.Patch{AutoLogin: &on}}); e != nil {
		t.Fatal(e)
	}
	user, password := "new-user", "new-password"
	if _, e := setup.application.UpdateConfiguration(ctx, "configuration-1", config.Update{Patch: connectionconfig.Patch{AutoLogin: &off, Username: &user}, Password: &password}); e != nil {
		t.Fatal(e)
	}
	if _, _, e := setup.application.attemptAutomaticLogin(ctx, nil); e != nil {
		t.Fatal(e)
	}
	sessions, e := setup.application.ListSessions(ctx)
	if e != nil || len(sessions) != 0 {
		t.Fatal("committed disable started a Session")
	}
	b := appTestConfiguration("configuration-b")
	b.AutoLogin = true
	if _, e := setup.application.CreateConfiguration(ctx, b, "b-password", false); e != nil {
		t.Fatal(e)
	}
	if _, _, e := setup.application.attemptAutomaticLogin(ctx, nil); e != nil {
		t.Fatal(e)
	}
	sessions, e = setup.application.ListSessions(ctx)
	if e != nil || len(sessions) != 1 || sessions[0].ConfigurationID != "configuration-b" {
		t.Fatal("automatic login did not follow committed choice")
	}
}

// Err fails at an existing context boundary, without a production injection hook.
type automaticFailureContext struct {
	context.Context
	calls, failAt int
	cause         error
}

func (ctx *automaticFailureContext) Err() error {
	ctx.calls++
	if ctx.calls >= ctx.failAt {
		return ctx.cause
	}
	return nil
}

func TestAutomaticLoginRetainsContextAndStartCausesWithSafeText(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failAt int
		start  bool
	}{
		{"canceled before reading policy", 1, false}, {"start resolution", 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup := newApplicationTestSetup(t)
			defer setup.cleanup()
			if tc.start {
				enable := true
				if _, err := setup.application.UpdateConfiguration(context.Background(), "configuration-1", config.Update{Patch: connectionconfig.Patch{AutoLogin: &enable}}); err != nil {
					t.Fatal(err)
				}
			}
			cause := errors.New("account-marker password-marker /private/path cause-marker")
			ctx := &automaticFailureContext{Context: context.Background(), failAt: tc.failAt, cause: cause}
			_, _, err := setup.application.attemptAutomaticLogin(ctx, nil)
			if err == nil || err.Error() != "automatic_login_failed" {
				t.Fatalf("unsafe failure: %v", err)
			}
			var safe *automaticLoginFailure
			var original *document.Failure
			if !errors.As(err, &safe) {
				t.Fatal("automatic login failure wrapper lost")
			}
			if tc.start {
				var resolution *ResolutionFailure
				if !errors.As(err, &original) || original.DiagnosticCause() != cause ||
					!errors.As(err, &resolution) || safe.Unwrap() != resolution || resolution.Unwrap() != original {
					t.Fatal("start return object was replaced")
				}
			} else if safe.Unwrap() != cause {
				t.Fatal("context cause was replaced")
			}
			if sessions, err := setup.application.ListSessions(context.Background()); err != nil || len(sessions) != 0 {
				t.Fatal("failure created a Session")
			}
		})
	}
}

func TestAutomaticLoginFailureUnwrapPreservesSentinelIdentity(t *testing.T) {
	cause := errors.New("account-marker password-marker /private/path cause-marker")
	err := &automaticLoginFailure{cause: cause}
	if err.Unwrap() != cause || !errors.Is(err, cause) || err.Error() != "automatic_login_failed" {
		t.Fatal("safe wrapper lost identity or echoed cause")
	}
}

type automaticLoginTestWallet struct {
	locked          atomic.Bool
	providerFailure credentialstore.Code
	change          chan struct{}
	secret          []byte
}

func (w *automaticLoginTestWallet) Put(_ context.Context, _ credentialstore.Reference, secret []byte) error {
	w.secret = append([]byte(nil), secret...)
	return nil
}
func (w *automaticLoginTestWallet) Read(context.Context, credentialstore.Reference) ([]byte, error) {
	if w.locked.Load() {
		return nil, errors.Join(credentialstore.Code("private provider diagnostic marker"), credentialstore.CodeLocked)
	}
	if w.providerFailure != "" {
		return nil, w.providerFailure
	}
	if len(w.secret) == 0 {
		return nil, credentialstore.CodeMissing
	}
	return append([]byte(nil), w.secret...), nil
}
func (*automaticLoginTestWallet) Delete(context.Context, credentialstore.Reference) error { return nil }
func (w *automaticLoginTestWallet) Unlock(context.Context, credentialstore.Reference) error {
	w.locked.Store(false)
	close(w.change)
	return nil
}
func (w *automaticLoginTestWallet) WaitForChange(ctx context.Context, _ credentialstore.Reference) error {
	select {
	case <-w.change:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestStartupAndManualCredentialGuidanceRetainsRepairableConfiguration(t *testing.T) {
	for _, code := range []credentialstore.Code{
		credentialstore.CodeMissing, credentialstore.CodeLocked, credentialstore.CodeUnavailable, credentialstore.CodeHelperFailure,
	} {
		t.Run(string(code), func(t *testing.T) {
			ctx := t.Context()
			wallet := &automaticLoginTestWallet{change: make(chan struct{})}
			setup := newApplicationTestSetupWithWallet(t, wallet)
			defer setup.cleanup()
			app := setup.application
			dispatcher := newIPCDispatcher(app, "test", "test", launchcontract.Options{Mode: launchcontract.ModeHeadless}, nil)
			defer dispatcher.cancelMemberOperations()
			const id = "configuration-1"
			if _, failure := dispatcher.handle(ctx, contract.MethodOrdinaryAutomationUpdate, json.RawMessage(`{"autoLogin":true}`)); failure != nil {
				t.Fatal(failure)
			}
			switch code {
			case credentialstore.CodeMissing:
				wallet.secret = nil
			case credentialstore.CodeLocked:
				wallet.locked.Store(true)
			case credentialstore.CodeUnavailable:
				wallet.providerFailure = credentialstore.CodeNoProvider
			case credentialstore.CodeHelperFailure:
				wallet.providerFailure = code
			}
			intent, err := app.captureAutomaticLogin(ctx)
			if err != nil || intent == nil {
				t.Fatalf("capture startup intent: %v, %v", intent, err)
			}
			for range 2 {
				if _, _, err := app.attemptAutomaticLogin(ctx, intent); !errors.Is(err, code) {
					t.Fatalf("startup failure = %v, want %v", err, code)
				}
			}
			read := func() contract.DaemonIssuesResult {
				t.Helper()
				raw, failure := dispatcher.handle(ctx, contract.MethodDaemonIssues, json.RawMessage(`{}`))
				if failure != nil {
					t.Fatal(failure)
				}
				issues, err := contract.DecodeDaemonIssues(raw)
				if err != nil {
					t.Fatal(err)
				}
				return issues
			}
			initial := read()
			if initial.Revision != 1 || len(initial.Issues) != 1 || initial.Issues[0].Code != string(code) ||
				initial.Issues[0].ConfigurationIDs[0] != id {
				t.Fatalf("startup issues = %+v, want one current issue for %s", initial, code)
			}
			row, err := app.GetConfiguration(ctx, id)
			if err != nil || !row.CredentialStored || row.Version != intent.version {
				t.Fatalf("stored configuration was not retained: version %q, stored %t, error %v", row.Version, row.CredentialStored, err)
			}
			start := func(version string) *contract.Error {
				t.Helper()
				body, err := json.Marshal(contract.ConfigurationStartPayload{ConfigurationID: id, ExpectedVersion: version})
				if err != nil {
					t.Fatal(err)
				}
				_, failure := dispatcher.handle(ctx, contract.MethodSessionStartConfiguration, body)
				return failure
			}
			if failure := start(row.Version); failure == nil || failure.Code != string(code) {
				t.Fatalf("manual start = %#v, want stable code %s", failure, code)
			}
			if sessions, err := app.ListSessions(ctx); err != nil || len(sessions) != 0 {
				t.Fatalf("credential failure created a session: %d, %v", len(sessions), err)
			}

			switch code {
			case credentialstore.CodeMissing:
				payload := json.RawMessage(`{"configurationId":"configuration-1","password":"replacement-synthetic","passwordStorage":"keyring","allowInsecureStorage":false}`)
				if _, failure := dispatcher.handle(ctx, contract.MethodConfigurationSetPassword, payload); failure != nil {
					t.Fatal(failure)
				}
				if repaired := read(); len(repaired.Issues) != 0 || repaired.Revision <= initial.Revision {
					t.Fatalf("password replacement did not retire the stale issue: %+v", repaired)
				}
			case credentialstore.CodeLocked:
				wallet.locked.Store(false)
			case credentialstore.CodeUnavailable, credentialstore.CodeHelperFailure:
				wallet.providerFailure = ""
			}
			if failure := start(currentConfigurationVersion(t, setup.catalog, id)); failure != nil {
				t.Fatal(failure)
			}
			if repaired := read(); len(repaired.Issues) != 0 || repaired.Revision <= initial.Revision {
				t.Fatalf("successful manual start did not clear the issue: %+v", repaired)
			}
			if sessions, err := app.ListSessions(ctx); err != nil || len(sessions) != 1 {
				t.Fatalf("repaired configuration did not start: %d, %v", len(sessions), err)
			}
		})
	}
}

func TestAutomaticLoginReportsWalletWaitAndOnlyResubmitsCurrentIntent(t *testing.T) {
	for _, tc := range []struct {
		name          string
		edit          bool
		startManually bool
		stopManually  bool
		want          AutomaticLoginCredentialEvent
		wantSessions  int
	}{
		{"same intent", false, false, false, AutomaticLoginCredentialEvent{Phase: "resubmitted"}, 1},
		{"edited intent", true, false, false, AutomaticLoginCredentialEvent{Phase: "abandoned", ReasonCode: "configuration_changed"}, 0},
		{"started manually", false, true, false, AutomaticLoginCredentialEvent{Phase: "abandoned", ReasonCode: "intent_not_active"}, 1},
		{"manually started and stopped before retry", false, true, true, AutomaticLoginCredentialEvent{Phase: "abandoned", ReasonCode: "intent_not_active"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wallet := &automaticLoginTestWallet{change: make(chan struct{})}
			setup := newApplicationTestSetupWithWallet(t, wallet)
			defer setup.cleanup()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			enable := true
			if _, err := setup.application.UpdateConfiguration(ctx, "configuration-1", config.Update{Patch: connectionconfig.Patch{AutoLogin: &enable}}); err != nil {
				t.Fatal(err)
			}
			wallet.locked.Store(true)
			events := make(chan AutomaticLoginCredentialEvent, 2)
			done := make(chan error, 1)
			intent, err := setup.application.captureAutomaticLogin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			runtime := &Runtime{application: setup.application, startupLogin: intent}
			go func() {
				done <- runtime.PerformAutomaticLogin(ctx, func(event AutomaticLoginCredentialEvent) { events <- event })
			}()
			await := func(want AutomaticLoginCredentialEvent) {
				t.Helper()
				select {
				case got := <-events:
					if got != want {
						t.Fatalf("credential event = %+v, want %+v", got, want)
					}
				case <-ctx.Done():
					t.Fatal("credential event not delivered")
				}
			}
			await(AutomaticLoginCredentialEvent{Phase: "waiting", ReasonCode: "credential_locked"})
			if sessions, err := setup.application.ListSessions(ctx); err != nil || len(sessions) != 0 {
				t.Fatalf("wallet is locked but created a session: %d, %v", len(sessions), err)
			}
			if tc.edit {
				enable = false
				if _, err := setup.application.UpdateConfiguration(ctx, "configuration-1", config.Update{Patch: connectionconfig.Patch{AutoLogin: &enable}}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.startManually {
				// Permit the explicit read before notifying the automatic waiter.
				wallet.locked.Store(false)
				result, err := setup.application.StartConfigurationAuthentication(ctx, "configuration-1")
				if err != nil || result.Outcome != SessionStartCreated {
					t.Fatalf("manual start = %q, %v", result.Outcome, err)
				}
				if tc.stopManually {
					if _, err := setup.application.StopSession(ctx, result.SessionID); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := wallet.Unlock(ctx, ""); err != nil {
				t.Fatal(err)
			}
			await(tc.want)
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("automatic login did not return")
			}
			if sessions, err := setup.application.ListSessions(ctx); err != nil || len(sessions) != tc.wantSessions {
				t.Fatalf("sessions = %d, want %d, error = %v", len(sessions), tc.wantSessions, err)
			} else if tc.stopManually && sessions[0].Intent != session.SuspendAuthentication {
				t.Fatal("startup retry resumed a session after the user stopped it")
			}
		})
	}
}
