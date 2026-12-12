package msi

import "testing"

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
