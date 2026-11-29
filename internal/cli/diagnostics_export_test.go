package cli

import (
	"bytes"
	"strings"
	"testing"

	"sidravia/internal/background/daemonctl"
)

func TestDiagnosticsExportCommandValidatesArgumentsBeforeDispatch(t *testing.T) {
	calls := 0
	var gotPath string
	var gotFull bool
	var output bytes.Buffer
	deps := commandDependencies{
		diagnosticsExport: func(path string, full bool) error {
			calls++
			gotPath, gotFull = path, full
			return nil
		},
		output: &output,
	}
	for _, args := range [][]string{
		{"diagnostics"},
		{"help", "diagnostics"},
		{"diagnostics", "--help"},
		{"help", "diagnostics", "export"},
		{"diagnostics", "export", "--help"},
	} {
		output.Reset()
		if err := runCommand(args, deps); err != nil {
			t.Fatalf("help %q: %v", args, err)
		}
		if !strings.Contains(output.String(), "用法：") || calls != 0 {
			t.Fatalf("help %q dispatched or omitted usage: calls=%d output=%q", args, calls, output.String())
		}
	}
	for _, args := range [][]string{
		{"diagnostics", "export"},
		{"diagnostics", "export", "--output"},
		{"diagnostics", "export", "--output="},
		{"diagnostics", "export", "--output", ""},
		{"diagnostics", "export", "--output", "path", "extra"},
		{"diagnostics", "export", "--unknown", "value"},
		{"diagnostics", "export", "--output", "bad\x00path"},
	} {
		if err := runCommand(args, deps); err == nil {
			t.Errorf("invalid arguments %q accepted", args)
		}
		if calls != 0 {
			t.Fatalf("invalid arguments %q dispatched", args)
		}
	}
	if err := runCommand([]string{"diagnostics", "export", "--output", "new.json"}, deps); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || gotPath != "new.json" || gotFull {
		t.Fatalf("dispatch count/path = %d/%q", calls, gotPath)
	}
	if err := runCommand([]string{"diagnostics", "export", "--full", "--output", "full.json"}, deps); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || gotPath != "full.json" || !gotFull {
		t.Fatalf("full dispatch count/path/flag = %d/%q/%t", calls, gotPath, gotFull)
	}
}

func TestDiagnosticsExportDefaultDependencyIsWired(t *testing.T) {
	identity, err := daemonctl.NewIdentity("0.1.0-dev", "cli-build")
	if err != nil {
		t.Fatal(err)
	}
	if defaultCommandDependencies(t.Context(), identity).diagnosticsExport == nil {
		t.Fatal("diagnostics export dependency is nil")
	}
}
