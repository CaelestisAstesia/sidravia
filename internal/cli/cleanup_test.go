package cli

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
)

func TestCleanupCommandRoutesExplicitPreviewConsent(t *testing.T) {
	var out bytes.Buffer
	token := strings.Repeat("a", 64)
	var invocations [][]string
	invoke := func(_ context.Context, args []string) ([]byte, error) {
		invocations = append(invocations, args)
		if slices.Equal(args, []string{"cleanup", "status"}) {
			return []byte(`{"version":1,"ok":true,"code":"ok","supported":true,"confirmation":"` + token + `"}`), nil
		}
		return []byte(`{"version":1,"ok":true,"code":"cleanup_completed","supported":true}`), nil
	}

	run := func(args ...string) error {
		cmd := newCleanupCommand(&out, invoke)
		cmd.SetArgs(args)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		return cmd.Execute()
	}
	if err := run("apply"); err == nil || len(invocations) != 0 {
		t.Fatal("cleanup without consent invoked manager")
	}
	if err := run("status"); err != nil || !strings.Contains(out.String(), token) {
		t.Fatalf("missing confirmation in preview: %v", err)
	}
	if err := run("apply", "--confirm", token); err != nil || len(invocations) != 2 ||
		!slices.Equal(invocations[1], []string{"cleanup", "apply", "--confirm", token}) {
		t.Fatalf("explicit cleanup did not forward confirmation: %v", err)
	}
}
