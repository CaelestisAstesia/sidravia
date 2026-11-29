package update

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"sidravia/internal/background/logging"
	"sidravia/internal/release"
	"sidravia/internal/update/internal/request"
)

func TestNonMutatingCommandsAndExplicitApplyConfirmation(t *testing.T) {
	for _, item := range []struct {
		args []string
		code string
		exit int
	}{{[]string{"--help"}, "ok", 0}, {[]string{"version"}, "ok", 0}, {[]string{"invalid"}, "invalid_arguments", 1}, {[]string{"download"}, "invalid_arguments", 1}, {[]string{"apply", "--candidate", "1:2"}, "confirmation_required", 1}} {
		var out bytes.Buffer
		exit := Run(context.Background(), item.args, "0.4.0-alpha.1", "fixture", &out)
		var result request.Outcome
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Code != item.code || exit != item.exit {
			t.Fatalf("%v %s %d", item.args, result.Code, exit)
		}
	}
}

func TestApplyFailureRecordsSafeOutcomeOutsideReceipt(t *testing.T) {
	var out, diagnostics bytes.Buffer
	ctx := logging.WithProcessLogger(t.Context(), &diagnostics, "updater")
	exit := Run(ctx, []string{"apply", "--candidate", "private-marker"}, "0.4.0-alpha.1", "fixture", &out)
	var result request.Outcome
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || exit != 1 || result.Code != "confirmation_required" {
		t.Fatalf("exit=%d receipt=%q error=%v", exit, out.String(), err)
	}
	got := diagnostics.String()
	for _, field := range []string{"event=update_operation_started", "event=update_operation_failed", "reason_code=confirmation_required"} {
		if !strings.Contains(got, field) {
			t.Errorf("missing diagnostic field %s: %s", field, got)
		}
	}
	if strings.Contains(got, "private-marker") {
		t.Fatal("operator input appeared in diagnostics")
	}
}

func TestPublisherTrustFailureHasStableSafeCode(t *testing.T) {
	err := fmt.Errorf("private release details: %w", release.ErrUntrusted)
	if request.SourceCode(err) != "publisher_untrusted" || strings.Contains(request.SourceMessage(err), "private release details") {
		t.Fatal("publisher failure lost its safe public boundary")
	}
}
