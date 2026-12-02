package daemonctl

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"sidravia/internal/ipc/contract"
)

func TestDesktopReplyNeverPublishesTokenForAdvancedMode(t *testing.T) {
	var result DesktopBootstrapResult
	result.Status.SessionMode = contract.SessionMulti
	var out bytes.Buffer
	if err := WriteDesktopReply(&out, Identity{}, 42, result); !errors.Is(err, ErrMultiSession) || out.Len() != 0 {
		t.Fatalf("unexpected reply: %v, %d bytes", err, out.Len())
	}
}

func TestExplicitSessionModeRejectsUnknownAndNull(t *testing.T) {
	for _, tc := range []struct {
		payload string
		valid   bool
	}{
		{`{}`, true}, {`{"sessionMode":"single"}`, true}, {`{"sessionMode":"multi"}`, true},
		{`{"sessionMode":null}`, false}, {`{"sessionMode":"other"}`, false}, {`{"sessionMode":0}`, false},
	} {
		var s contract.StatusResult
		if err := json.Unmarshal([]byte(tc.payload), &s); (err == nil) != tc.valid {
			t.Errorf("%s: %v", tc.payload, err)
		}
	}
}
