package application

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/connection/auth/protocol"
	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/connection/configstore"
	"sidravia/internal/ipc/contract"
)

func TestStartupReportsOnlyUnresolvedLegacyOrdinaryLoginConflicts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		conflict bool
		skip     bool
		multi    bool
		want     bool
	}{
		{name: "legacy conflict", conflict: true, want: true},
		{name: "legacy conflict when skipping startup login", conflict: true, skip: true, want: true},
		{name: "no conflict", skip: true},
		{name: "advanced is unaffected", conflict: true, multi: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := newControlledAppStore()
			dir := t.TempDir()
			paths := Paths{Configurations: filepath.Join(dir, "configurations.json"), Profiles: filepath.Join(dir, "profiles")}
			catalog, err := configstore.OpenCatalog(ctx, store, paths.Configurations)
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range []connectionconfig.ID{"configuration-1", "configuration-2"} {
				if _, err := catalog.Create(ctx, appTestConfiguration(id), "synthetic", false); err != nil {
					t.Fatal(err)
				}
			}
			if tc.conflict {
				seedLegacyLoginConflict(t, store, paths.Configurations)
			}
			registry, err := protocol.NewAuthenticationProtocolRegistry(&appTestProtocolFactory{id: "drcom"})
			if err != nil {
				t.Fatal(err)
			}
			options := launchcontract.Options{Mode: launchcontract.ModeHeadless, SkipAutoLogin: tc.skip}
			if tc.multi {
				options.SessionMode = contract.SessionMulti
			}
			runtime, err := Open(ctx, store, paths, registry, appTestHostInfo(), appSupervisorDeps(), "test", "test", options, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := runtime.Close(); err != nil {
					t.Error(err)
				}
			})
			read := func() contract.DaemonIssuesResult {
				t.Helper()
				result, failure := runtime.HandleIPC(ctx, contract.MethodDaemonIssues, json.RawMessage(`{}`))
				if failure != nil {
					t.Fatal(failure)
				}
				issues, err := contract.DecodeDaemonIssues(result)
				if err != nil {
					t.Fatal(err)
				}
				return issues
			}
			before := read()
			if !tc.want {
				if len(before.Issues) != 0 {
					t.Fatalf("unexpected issues: %+v", before)
				}
				return
			}
			if len(before.Issues) != 1 || !slices.Equal(before.Issues[0].ConfigurationIDs, []string{"configuration-1", "configuration-2"}) ||
				runtime.application.catalog.OrdinaryAutomation().AutoLogin || runtime.startupLogin != nil {
				t.Fatalf("unresolved legacy conflict = %+v, want two IDs and automatic login off", before)
			}
			update := json.RawMessage(`{"autoLogin":true}`)
			if _, failure := runtime.HandleIPC(ctx, contract.MethodOrdinaryAutomationUpdate, update); failure != nil {
				t.Fatal(failure)
			}
			if after := read(); len(after.Issues) != 0 || after.Revision <= before.Revision {
				t.Fatalf("explicit settings did not resolve conflict: %+v", after)
			}
		})
	}
}

func seedLegacyLoginConflict(t *testing.T, store *controlledAppStore, path string) {
	t.Helper()
	var legacy struct {
		SchemaVersion  int              `json:"schemaVersion"`
		Configurations []map[string]any `json:"configurations"`
	}
	if err := json.Unmarshal(store.data[path], &legacy); err != nil {
		t.Fatal(err)
	}
	// Model the old plaintext format without a credential cleanup queue.
	legacy.SchemaVersion = 4
	for _, configuration := range legacy.Configurations {
		configuration["autoLogin"] = true
	}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	store.data[path] = data
}
