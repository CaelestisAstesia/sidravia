package msi

import "testing"

func TestMachineUpgradePair(t *testing.T) {
	// Independent vectors from packaging/windows/msi/build.py product_identity.
	a := Product{"{C4EF4D91-3E7A-5D42-A8E8-0C5077A74CA6}", "0.8.1"}
	b := Product{"{56BF3C83-39AC-5F9C-AD0F-AE94151AA347}", "0.8.2"}
	c := Product{"{C40F2909-1382-5438-902C-881412CBF26F}", "0.8.3"}
	trial := Product{trialA, a.Version}
	mismatched := Product{a.Code, b.Version}
	for _, tt := range []struct {
		name, action string
		current      Product
		related      string
		products     []Product
		want         bool
	}{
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
