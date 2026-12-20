package msi

import (
	"runtime"
	"testing"
)

func TestMachineUpgradePair(t *testing.T) {
	// Independent vectors from packaging/windows/msi/build.py product_identity.
	a := Product{"{C4EF4D91-3E7A-5D42-A8E8-0C5077A74CA6}", "0.8.1"}
	b := Product{"{56BF3C83-39AC-5F9C-AD0F-AE94151AA347}", "0.8.2"}
	c := Product{"{C40F2909-1382-5438-902C-881412CBF26F}", "0.8.3"}
	foreign := Product{"{ABC3095C-5A81-56FE-87A0-C9452F2436FE}", a.Version}
	if runtime.GOARCH == "arm64" {
		a, foreign = foreign, a
		b.Code = "{DFB47790-CD2C-5852-B807-576A0BA12A9A}"
		c.Code = "{7433BBD5-632F-54F2-A9F3-DC48B0EB7870}"
	}
	const trialA = "{E624FA0B-CB26-5112-83BD-2279B570F3F2}"
	const trialB = "{12074DE4-B8D3-55F5-AD9E-5FF4E2881EA0}"
	user := Product{"{2919CE0D-2123-5494-9DF7-61BC7DF21B84}", a.Version}
	if runtime.GOARCH == "arm64" {
		user.Code = "{18DA9D7E-83F6-5D5A-B928-36FD3935FE9D}"
	}
	trial := Product{trialA, a.Version}
	mismatched := Product{a.Code, b.Version}
	for _, tt := range []struct {
		name, action string
		current      Product
		related      string
		products     []Product
		want         bool
	}{
		{"foreign-install", "install", foreign, "", nil, false},
		{"foreign-predecessor", "install", b, foreign.Code, []Product{foreign}, false},
		{"fresh", "install", a, "", nil, true},
		{"ordinary-remove", "remove", a, "", []Product{a}, true},
		{"upgrade", "install", b, a.Code, []Product{a}, true},
		{"nested-remove", "replace", a, b.Code, []Product{a, b}, true},
		{"hidden-predecessor", "install", b, "", []Product{a}, false},
		{"fabricated-predecessor", "install", b, a.Code, nil, false},
		{"another-predecessor", "install", c, b.Code, []Product{a}, false},
		{"two-predecessors", "install", c, a.Code, []Product{a, b}, false},
		{"spoofed-nested-remove", "replace", a, b.Code, []Product{a}, false},
		{"missing-current", "replace", a, b.Code, []Product{b, c}, false},
		{"ordinary-remove-with-other", "remove", a, b.Code, []Product{a}, false},
		{"mismatched-version", "remove", a, "", []Product{mismatched}, false},
		{"substituted-code", "install", mismatched, "", nil, false},
		{"downgrade", "install", a, b.Code, []Product{b}, false},
		{"nested-downgrade", "replace", b, a.Code, []Product{a, b}, false},
		{"same", "install", a, a.Code, []Product{a}, false},
		{"user-predecessor", "install", b, user.Code, []Product{user}, false},
		{"trial-remove", "remove", Product{trialB, b.Version}, "", []Product{{trialB, b.Version}}, false},
		{"trial-as-prior", "install", b, trial.Code, []Product{trial}, false},
		{"trial-as-successor", "replace", a, trialB, []Product{a, {trialB, b.Version}}, false},
		{"trial-install", "install", trial, "", nil, false},
		{"unknown", "reinstall", b, "", nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			installed := make(map[string]Product)
			for _, p := range tt.products {
				installed[p.Code] = p
			}
			if got := machineUpgradePair("check-service-"+tt.action, tt.current, tt.related, installed); got != tt.want {
				t.Fatalf("accepted=%v, want %v", got, tt.want)
			}
		})
	}
}
