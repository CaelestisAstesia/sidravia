package daemonctl

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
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

func TestServiceBootstrapPublishesOnlyVerifiedServiceIdentity(t *testing.T) {
	identity := testIdentity(t)
	result := DesktopBootstrapResult{Status: contract.StatusResult{Mode: contract.DaemonModeWindowsService, Status: "running", PID: 17, ProductVersion: identity.ProductVersion, BuildID: identity.BuildID}, serviceGeneration: strings.Repeat("a", 64)}
	var out bytes.Buffer
	if err := WriteDesktopReply(&out, identity, 42, result); err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc) != 6 || doc["mode"] != contract.DaemonModeWindowsService || doc["serviceGeneration"] != result.serviceGeneration || doc["daemonPid"] != float64(17) || doc["buildId"] != identity.BuildID || doc["productVersion"] != identity.ProductVersion || doc["schemaVersion"] != float64(1) {
		t.Fatal("unexpected service bootstrap contract")
	}
	for _, change := range []func(*DesktopBootstrapResult){
		func(r *DesktopBootstrapResult) { r.Info = runtime(17) },
		func(r *DesktopBootstrapResult) { r.serviceGeneration = "" },
		func(r *DesktopBootstrapResult) { r.Status.BuildID = "stale" },
		func(r *DesktopBootstrapResult) { r.Status.DesktopOwnerPID = intPtr(42) },
	} {
		out.Reset()
		bad := result
		change(&bad)
		if err := WriteDesktopReply(&out, identity, 42, bad); !errors.Is(err, ErrInvalidDesktopReply) || out.Len() != 0 {
			t.Fatalf("invalid service bootstrap %v", err)
		}
	}
}
