package serviceswitch

import (
	"sidravia/internal/installation/userservice"
	"testing"
)

func TestStartRequiresSameServiceGeneration(t *testing.T) {
	for _, tc := range []struct {
		running     bool
		main, ready int
		want        bool
	}{
		{true, 42, 42, true}, {true, 43, 42, false}, {true, 0, 0, false}, {false, 42, 42, false},
	} {
		if matchesReadyService(userservice.ServiceState{Running: tc.running, MainPID: tc.main}, tc.ready) != tc.want {
			t.Errorf("unexpected confirmation: %+v", tc)
		}
	}
}
