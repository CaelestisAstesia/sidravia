package cli

import (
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
