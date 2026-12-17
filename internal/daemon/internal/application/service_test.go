package application

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/connection/auth/protocol"
	"sidravia/internal/connection/configstore"
	"sidravia/internal/connection/configstore/credentialstore"
	"sidravia/internal/daemon/internal/session"
	"sidravia/internal/document"
	"sidravia/internal/installation/layout"
	"sidravia/internal/ipc/contract"
)

func TestWindowsServiceUsesProtectedConfigurationAndSessionHandlers(t *testing.T) {
	ctx := t.Context()
	store := newControlledAppStore()
	path := filepath.Join(t.TempDir(), "catalog.json")
	wallet := &automaticLoginTestWallet{}
	catalog, err := configstore.OpenKeyringOnlyCatalog(ctx, store, path, wallet)
	if err != nil {
		t.Fatal(err)
	}
	setup := applicationTestSetupWithCatalog(t, catalog, store)
	defer setup.cleanup()
	handler := testIPCHandler(t, setup.application, "version", "build", launchcontract.WindowsService())
	const marker = "synthetic-service-credential"
	call := func(method, body string) json.RawMessage {
		t.Helper()
		data, problem := handler(ctx, method, json.RawMessage(body))
		if problem != nil || bytes.Contains(data, []byte(marker)) {
			t.Fatalf("%s failed or exposed a password: %v", method, problem)
		}
		return data
	}
	const cfg = `{"configurationId":"campus","institutionProfileId":"profile-1","username":"user","password":"` + marker + `","networkBindingPolicy":{"mode":"automatically_select_latest_available"},"allowInsecureStorage":true,"autoLogin":false,"autoReconnect":false`
	if _, problem := handler(ctx, contract.MethodConfigurationCreate, json.RawMessage(cfg+`,"passwordStorage":"plaintext"}`)); problem == nil || problem.Code != string(credentialstore.CodeUnsupported) {
		t.Fatalf("explicit plaintext storage: %v", problem)
	}
	call(contract.MethodConfigurationCreate, cfg+`}`)
	data, exists, err := store.Read(ctx, path, 1<<20)
	if err != nil || !exists || bytes.Contains(data, []byte(marker)) || string(wallet.secret) != marker {
		t.Fatal("service password was not stored exclusively in the wallet")
	}
	app := setup.application
	if intent, err := app.captureAutomaticLogin(ctx); err != nil || intent != nil {
		t.Fatal("a saved password alone must not authorize startup", err)
	}
	call(contract.MethodOrdinaryAutomationUpdate, `{"autoLogin":true}`)
	policy := call(contract.MethodOrdinaryAutomationGet, `{}`)
	var current configstore.OrdinaryAutomation
	if json.Unmarshal(policy, &current) != nil || !current.AutoLogin || current.SelectedConfigurationID != "campus" {
		t.Fatal("service policy did not select the saved configuration")
	}
	intent, err := app.captureAutomaticLogin(ctx)
	if err != nil || intent == nil || intent.id != "campus" {
		t.Fatal("enabled service policy did not produce a startup intent", err)
	}
	call(contract.MethodOrdinaryAutomationUpdate, `{"autoLogin":false}`)
	if pending, outcome, err := app.attemptAutomaticLogin(ctx, intent); pending != nil || outcome != "" || err != nil {
		t.Fatal("disabled service policy did not retire the startup intent", err)
	}
	call(contract.MethodConfigurationList, `{}`)
	const id = `{"configurationId":"campus"}`
	call(contract.MethodConfigurationGet, id)
	version := currentConfigurationVersion(t, catalog, "campus")
	call(contract.MethodConfigurationUpdate, `{"configurationId":"campus","expectedVersion":"`+version+`","displayName":"updated"}`)
	factory := &editFactory{appTestProtocolFactory: appTestProtocolFactory{id: "drcom"}, credentials: make(chan protocol.AuthenticationProtocolRunCreationInputs, 1)}
	registry, err := protocol.NewAuthenticationProtocolRegistry(factory)
	if err != nil {
		t.Fatal(err)
	}
	setup.application.authenticationResolver.protocols = registry
	if err := setup.application.ApplySystemNetworkSnapshot(ctx, appTestNetworkSnapshot(t, 1)); err != nil {
		t.Fatal(err)
	}
	started := call(contract.MethodSessionStartConfiguration, id)
	var start contract.SessionStartResult
	if json.Unmarshal(started, &start) != nil || start.Session.ConfigurationID != "campus" || start.Session.AuthenticationSessionID == "" {
		t.Fatal("missing service session")
	}
	sid := session.AuthenticationSessionID(start.Session.AuthenticationSessionID)
	waitForApplicationSessionState(t, setup.application, sid, session.Authenticated)
	select {
	case input := <-factory.credentials:
		if input.AuthenticationCredential.Username != "user" || input.AuthenticationCredential.Password != marker {
			t.Fatal("service authentication used unexpected credentials")
		}
	default:
		t.Fatal("no protocol run received the resolved credential")
	}
	call(contract.MethodSessionForConfiguration, id)
	call(contract.MethodSessionList, `{}`)
	call(contract.MethodSessionStopConfiguration, id)
	waitForApplicationSessionState(t, setup.application, sid, session.Suspended)
}

func TestWindowsServiceRejectsMismatchedLayoutAndPlaintextCatalog(t *testing.T) {
	ctx := t.Context()
	store := newControlledAppStore()
	root := t.TempDir()
	path := filepath.Join(root, layout.ConfigurationsFileName)
	profiles := filepath.Join(root, "institution-profiles")
	desktop, err := configstore.OpenCatalogWithCredentials(ctx, store, path, &automaticLoginTestWallet{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := desktop.CreateWithStorage(ctx, appTestConfiguration("configuration-1"), "desktop-only", configstore.CreateOptions{StorageMode: configstore.StoragePlaintext}); err != nil {
		t.Fatal(err)
	}
	before, _, _ := store.Read(ctx, path, 1<<20)
	service := layout.Layout{Mode: layout.ModeInstalled, ConfigurationsPath: path, InstitutionProfilesDirectory: profiles}
	open := func(paths Paths) error {
		t.Helper()
		rt, err := Open(ctx, store, paths, nil, appTestHostInfo(), appSupervisorDeps(), "version", "build", launchcontract.WindowsService(), nil)
		if rt != nil {
			_ = rt.Close()
			rt.Wait()
			t.Fatal("accepted an invalid service catalog")
		}
		return err
	}
	for _, paths := range []Paths{
		{Configurations: path, Profiles: profiles},
		{Configurations: path, Profiles: root, CredentialLayout: &service},
		{Configurations: filepath.Join(root, "other.json"), Profiles: profiles, CredentialLayout: &service},
	} {
		if err := open(paths); !errors.Is(err, launchcontract.ErrInvalidOptions) {
			t.Fatalf("expected layout rejection before catalog access: %v", err)
		}
	}
	err = open(Paths{Configurations: path, Profiles: profiles, CredentialLayout: &service})
	var failure *document.Failure
	if !errors.As(err, &failure) || failure.Code() != document.FailurePermissionDenied {
		t.Fatalf("expected plaintext catalog rejection: %v", err)
	}
	after, _, _ := store.Read(ctx, path, 1<<20)
	if !bytes.Equal(before, after) {
		t.Fatal("service mutated a rejected catalog")
	}
}
