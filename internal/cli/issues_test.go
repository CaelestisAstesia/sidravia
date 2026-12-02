package cli

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"

	"sidravia/internal/ipc/contract"
)

func TestIssueTextDisplaysActionForKnownIssue(t *testing.T) {
	for _, tc := range []struct {
		code string
		ids  []string
		want bool
	}{
		{contract.ErrorCodeConfigurationAutoLoginConflict, []string{"a", "b"}, true},
		{"unknown", []string{"a", "b"}, false},
	} {
		msg := issueText(contract.DaemonIssuesResult{Issues: []contract.DaemonIssue{{Code: tc.code, ConfigurationIDs: tc.ids}}})
		if (msg != "") != tc.want || tc.want && !(strings.Contains(msg, "a、b") && strings.Contains(msg, "--auto-login false")) {
			t.Fatalf("unexpected hint %q", msg)
		}
	}
}

func TestWatchNoticesScopeRevisionsToDaemonGeneration(t *testing.T) {
	var notices watchNotices
	var out bytes.Buffer
	first, second := sha256.Sum256([]byte("generation one")), sha256.Sum256([]byte("generation two"))
	issue := contract.DaemonIssuesResult{Revision: 1, Issues: []contract.DaemonIssue{{Code: contract.ErrorCodeConfigurationAutoLoginConflict, ConfigurationIDs: []string{"a", "b"}}}}
	for _, tc := range []struct {
		name       string
		generation [sha256.Size]byte
		result     contract.DaemonIssuesResult
		want       string
	}{
		{"first snapshot", first, issue, issueText(issue)},
		{"reconnect to same daemon", first, issue, ""},
		{"new daemon with identical snapshot", second, issue, issueText(issue)},
		{"repeat snapshot on new daemon", second, issue, ""},
		{"new daemon starts clear", first, contract.DaemonIssuesResult{}, ""},
	} {
		out.Reset()
		notices.display(tc.generation, tc.result, &out)
		if got := strings.TrimSpace(out.String()); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
