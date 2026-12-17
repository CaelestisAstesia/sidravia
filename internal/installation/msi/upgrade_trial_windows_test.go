package msi

import (
	"slices"
	"testing"
)

func TestUpgradeTrialOwner(t *testing.T) {
	for _, tc := range []struct {
		code     string
		removing bool
		want     Product
	}{
		{trialA, false, Product{}},
		{trialA, true, Product{trialA, "0.8.1"}},
		{trialB, false, Product{trialA, "0.8.1"}},
		{trialB, true, Product{trialB, "0.8.2"}},
	} {
		if got, err := trialOwner(tc.code, tc.removing); err != nil || got != tc.want {
			t.Fatalf("%s removing=%t owner=%v err=%v", tc.code, tc.removing, got, err)
		}
	}
	for _, removing := range []bool{false, true} {
		if _, err := trialOwner("{C4EF4D91-3E7A-5D42-A8E8-0C5077A74CA6}", removing); err == nil {
			t.Fatal("regular machine product entered upgrade trial")
		}
	}
}

func TestUpgradeTrialReplacementOwners(t *testing.T) {
	a, b := Product{trialA, "0.8.1"}, Product{trialB, "0.8.2"}
	for _, tc := range []struct {
		code, action string
		owners       []Product
		replacing    bool
	}{
		{trialA, "check-trial-install", nil, false},
		{trialA, "check-trial-remove", []Product{a}, false},
		{trialB, "check-trial-install", []Product{a}, true},
		{trialA, "check-trial-replace", []Product{a, b}, true},
		{trialB, "check-trial-remove", []Product{b}, false},
	} {
		owners, replacing, err := trialOwners(tc.code, tc.action)
		if err != nil || !slices.Equal(owners, tc.owners) || replacing != tc.replacing {
			t.Fatalf("%s %s: owners=%v replacing=%t err=%v", tc.code, tc.action, owners, replacing, err)
		}
	}
	for _, tc := range [][2]string{{trialB, "check-trial-replace"}, {trialA, "check-service-remove"}, {"{C4EF4D91-3E7A-5D42-A8E8-0C5077A74CA6}", "check-trial-replace"}} {
		if _, _, err := trialOwners(tc[0], tc[1]); err == nil {
			t.Fatalf("accepted %v", tc)
		}
	}
}
