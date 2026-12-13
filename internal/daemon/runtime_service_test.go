package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	host "sidravia/internal/daemon/internal/endpoint"
	"sidravia/internal/installation/layout"
)

func TestServiceStatusRunsWithoutUserDataOrAuthentication(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "APPDATA", "LOCALAPPDATA", "USERPROFILE"} {
		t.Setenv(name, root)
	}
	exe := t.TempDir()
	paths := layout.Layout{Mode: layout.ModeInstalled, ExecutableDirectory: exe, InstitutionProfilesDirectory: filepath.Join(exe, "institution-profiles")}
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
	if rt.observer != nil || rt.snapshotSink != nil || rt.automaticLogin != nil || rt.shutdown != nil || rt.networkTrace != nil {
		t.Fatal("status service opened network or application resources")
	}
	if !rt.hostCfg.WindowsService || rt.hostCfg.ServeLocal == nil || rt.hostCfg.RuntimeInfoPath != "" || rt.hostCfg.Handler != nil || rt.hostCfg.Token != "" {
		t.Fatal("service must publish only a local pipe")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := false
	rt.hostCfg.OnReady = func() { ready = true; cancel() }
	rt.hostRunner = func(ctx context.Context, cfg host.Config) error {
		cfg.OnReady()
		return ctx.Err()
	}
	if err := rt.run(ctx); err != nil || !ready {
		t.Fatalf("service ready=%v, shutdown=%v", ready, err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected user data: %v (%v)", entries, err)
	}
}
