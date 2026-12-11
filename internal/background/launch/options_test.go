package launch

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestParseValidatesModesAndOwner(t *testing.T) {
	for _, tc := range []struct {
		mode, owner, namespace string
		want                   Options
		bad                    bool
	}{
		{"", "", "", Headless(), false},
		{"headless", "", "", Headless(), false},
		{"desktop", "42", "", Options{Mode: ModeDesktop, DesktopOwnerPID: 42}, false},
		{"headless", "42", "", Options{}, true},
		{"desktop", "", "", Options{}, true},
		{"desktop", "0", "", Options{}, true},
		{"desktop", "-1", "", Options{}, true},
		{"desktop", "bad", "", Options{}, true},
		{"other", "", "", Options{}, true},
		{"windows_service", "", "", Options{}, true},
		{"headless", "", "isolated-1", Options{Mode: ModeHeadless, Namespace: "isolated-1"}, false},
		{"headless", "", "bad/name", Options{}, true},
		{"desktop", "42", "isolated-1", Options{Mode: ModeDesktop, DesktopOwnerPID: 42, Namespace: "isolated-1"}, false},
	} {
		got, err := Parse(tc.mode, tc.owner, tc.namespace)
		if tc.bad {
			if !errors.Is(err, ErrInvalidOptions) {
				t.Fatalf("Parse(%q,%q) err=%v", tc.mode, tc.owner, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("Parse(%q,%q)=%+v,%v want %+v", tc.mode, tc.owner, got, err, tc.want)
		}
	}
}

func TestChildEnvironmentIsExactAndDoesNotMutateParent(t *testing.T) {
	parent := []string{"PATH=x", "sidravia_daemon_mode=desktop", "SIDRAVIA_DESKTOP_OWNER_PID=99", "sidravia_desktop_owner_start=99", "sidravia_log_level=trace"}
	before := append([]string(nil), parent...)
	opts, err := Desktop(42)
	if err != nil {
		t.Fatal(err)
	}
	opts.DesktopOwnerStart = "123"
	got, err := ChildEnvironment(parent, opts, "debug")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"PATH=x", "SIDRAVIA_DAEMON_MODE=desktop", "SIDRAVIA_LOG_LEVEL=debug", "SIDRAVIA_MANAGED_LOG=1", "SIDRAVIA_DESKTOP_OWNER_PID=42", "SIDRAVIA_DESKTOP_OWNER_START=123"}
	if !slices.Equal(got, want) {
		t.Fatalf("env=%v want %v", got, want)
	}
	if !slices.Equal(parent, before) {
		t.Fatalf("parent mutated: %v", parent)
	}
}

func TestChildEnvironmentPropagatesNamespaceAndStripsInherited(t *testing.T) {
	parent := []string{"PATH=x", "sidravia_namespace=leaked", "SIDRAVIA_NAMESPACE=stale"}
	before := append([]string(nil), parent...)
	options, err := New(ModeHeadless, 0, "isolated-1")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ChildEnvironment(parent, options, "debug")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"PATH=x", "SIDRAVIA_DAEMON_MODE=headless", "SIDRAVIA_LOG_LEVEL=debug", "SIDRAVIA_MANAGED_LOG=1", "SIDRAVIA_NAMESPACE=isolated-1"}
	if !slices.Equal(got, want) {
		t.Fatalf("env=%v want %v", got, want)
	}
	if !slices.Equal(parent, before) {
		t.Fatalf("parent mutated: %v", parent)
	}
}

func TestChildEnvironmentProductionDropsNamespaceKey(t *testing.T) {
	parent := []string{"SIDRAVIA_NAMESPACE=stale", "PATH=x"}
	got, err := ChildEnvironment(parent, Headless(), "info")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(got, "SIDRAVIA_NAMESPACE=stale") {
		t.Fatalf("production child retained namespace key: %v", got)
	}
}

func TestRestartChildSuppressesAutomaticLoginAndDropsInheritedFlag(t *testing.T) {
	options, err := Desktop(42)
	if err != nil {
		t.Fatal(err)
	}
	options.SkipAutoLogin = true
	env, err := ChildEnvironment([]string{"SIDRAVIA_SKIP_AUTO_LOGIN=bad"}, options, "debug")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, v := range env {
		if v == "SIDRAVIA_SKIP_AUTO_LOGIN=1" {
			found++
		}
		if v == "SIDRAVIA_SKIP_AUTO_LOGIN=bad" {
			t.Fatal("inherited flag leaked")
		}
	}
	if found != 1 {
		t.Fatal(env)
	}
	options.SkipAutoLogin = false
	env, err = ChildEnvironment([]string{"SIDRAVIA_SKIP_AUTO_LOGIN=1"}, options, "info")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range env {
		if v == "SIDRAVIA_SKIP_AUTO_LOGIN=1" {
			t.Fatal("normal start suppresses login")
		}
	}
}

func TestOmittedLogLevelDefaultsToDebugWithoutInheritingTrace(t *testing.T) {
	env, err := ChildEnvironment([]string{"SIDRAVIA_LOG_LEVEL=trace"}, Headless(), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(env, "SIDRAVIA_LOG_LEVEL=debug") || slices.Contains(env, "SIDRAVIA_LOG_LEVEL=trace") {
		t.Fatalf("default child environment = %v", env)
	}
}

func TestChildEnvironmentDiscardsRetiredUpdateState(t *testing.T) {
	parent := []string{EnvMSIRecoveryOperation + "=" + strings.Repeat("a", 32), EnvRecoveryOperation + "=" + strings.Repeat("a", 32), EnvRecoveryToken + "=" + strings.Repeat("b", 32), EnvRecoveryConfiguration + "=old-config"}
	normal := Options{Mode: ModeDesktop, DesktopOwnerPID: 123, SkipAutoLogin: true}
	env, err := ChildEnvironment(parent, normal, "info")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "SIDRAVIA_UPDATE_") || strings.HasPrefix(entry, EnvMSIRecoveryOperation+"=") {
			t.Fatal("restart revived stale recovery", entry)
		}
	}
}

func TestWindowsServiceOwnershipIsNotInChildEnvironment(t *testing.T) {
	options := WindowsService()
	if !options.OwnedByWindowsService() || !options.SkipAutoLogin {
		t.Fatal("SCM ownership and inactive authentication are required")
	}
	if _, err := ChildEnvironment(nil, options, ""); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("unexpected error exporting SCM launch: %v", err)
	}
	options.SkipAutoLogin = false
	if err := options.Validate(); !errors.Is(err, ErrInvalidOptions) {
		t.Fatalf("unconfigured SCM launch allowed automatic login: %v", err)
	}
}
