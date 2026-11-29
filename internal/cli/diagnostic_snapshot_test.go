package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"sidravia/internal/cli/internal/clitest"
	"sidravia/internal/ipc/contract"
)

func TestFullDiagnosticsExportUsesExistingQueriesAndSharedArtifact(t *testing.T) {
	fixturePath := "../ipc/contract/testdata/v1/diagnostic_snapshot.json"
	data, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Status             json.RawMessage   `json:"status"`
		ConfigurationPages []json.RawMessage `json:"configurationPages"`
		SessionList        string            `json:"sessionList"`
		Network            json.RawMessage   `json:"network"`
		Expected           map[string]any    `json:"expected"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	queries := []struct {
		method  string
		payload string
		result  json.RawMessage
	}{
		{contract.MethodDaemonStatus, `{}`, fixture.Status},
		{contract.MethodConfigurationList, `{}`, fixture.ConfigurationPages[0]},
		{contract.MethodConfigurationList, `{"cursor":"next-fixture-page"}`, fixture.ConfigurationPages[1]},
		{contract.MethodSessionList, `{}`, json.RawMessage(fixture.SessionList)},
		{contract.MethodNetworkInterfaces, `{}`, fixture.Network},
	}
	newConnection := func(failLast bool) *clitest.FakeDaemonClient {
		index := 0
		return &clitest.FakeDaemonClient{CallFunc: func(method string, payload json.RawMessage) (contract.Response, error) {
			if index >= len(queries) {
				t.Fatalf("unexpected request %q", method)
			}
			want := queries[index]
			index++
			if method != want.method || string(payload) != want.payload {
				t.Fatalf("request = %s %s, want %s %s", method, payload, want.method, want.payload)
			}
			if index == len(queries) && failLast {
				return contract.Response{}, errors.New("private-transport-failure")
			}
			return contract.Response{OK: true, Result: want.result}, nil
		}}
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "full.json")
	connection := newConnection(false)
	if err := runDiagnosticsExport(diagnosticsExportDependencies(connection, io.Discard), path, true); err != nil {
		t.Fatal(err)
	}
	if connection.CallCount != len(queries) || connection.CloseCount != 1 {
		t.Fatalf("calls=%d closes=%d", connection.CallCount, connection.CloseCount)
	}
	full, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var actual map[string]any
	if err := json.Unmarshal(full, &actual); err != nil {
		t.Fatal(err)
	}
	capturedAt, _ := actual["capturedAt"].(string)
	if _, err := time.Parse(diagnosticTimeFormat, capturedAt); err != nil {
		t.Fatal(err)
	}
	delete(actual, "capturedAt")
	if !reflect.DeepEqual(actual, fixture.Expected) {
		t.Fatalf("unexpected full artifact: %s", full)
	}
	if bytes.Contains(full, []byte("private-")) || !bytes.HasSuffix(full, []byte("\n")) {
		t.Fatal("export contains private text or lacks newline")
	}
	if err := runDiagnosticsExport(diagnosticsExportDependencies(newConnection(false), io.Discard), path, true); err == nil {
		t.Fatal("full export overwrote output")
	}
	preserved, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(full, preserved) {
		t.Fatal("existing artifact changed")
	}

	failedPath := filepath.Join(dir, "failed.json")
	if err := runDiagnosticsExport(diagnosticsExportDependencies(newConnection(true), io.Discard), failedPath, true); err == nil {
		t.Fatal("full export succeeded after a failed query")
	}
	assertExportPathMissing(t, failedPath)
}
