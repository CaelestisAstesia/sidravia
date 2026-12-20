//go:build linux && !android

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/instancelock"
	"sidravia/internal/installation/layout"
	"sidravia/internal/ipc/contract"
	"sidravia/internal/ipc/server"
	"sidravia/internal/ipc/transport"
	"sidravia/internal/ipc/unixsocket"
)

func composeRuntime(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("SIDRAVIA_DEVELOPMENT", "1")
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("XDG_CACHE_HOME", root)
	t.Setenv("SIDRAVIA_NAMESPACE", "test-compose")
	ns, err := layout.NewNamespace("test-compose")
	if err != nil {
		t.Fatal(err)
	}
	paths, err := layout.ResolveNamespace(ns)
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(root, paths.RuntimeInfoPath); err != nil || !filepath.IsLocal(rel) {
		t.Fatal("expected isolated runtime path")
	}
	if err := os.MkdirAll(filepath.Dir(paths.RuntimeInfoPath), 0700); err != nil {
		t.Fatal(err)
	}
	return paths.RuntimeInfoPath
}

func checkComposeDown(t *testing.T, ctx context.Context, ids, outcomes []string, failures int) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "compose.json")
	data, err := json.Marshal(map[string][]string{"configurations": ids})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := newComposeCommand(daemonctl.Identity{ProductVersion: "1.0.0", BuildID: "test"})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"down", "--file", path})
	err = cmd.ExecuteContext(ctx)
	if (err != nil) != (failures != 0) {
		t.Fatalf("unexpected result: %v", err)
	}
	var report struct {
		Results           []memberResult
		Succeeded, Failed int
	}
	if e := json.Unmarshal(out.Bytes(), &report); e != nil || len(report.Results) != len(ids) || report.Failed != failures || report.Succeeded != len(ids)-failures {
		t.Fatalf("report %q (err=%v)", out.String(), err)
	}
	for i, id := range ids {
		if report.Results[i] != (memberResult{ConfigurationID: id, Outcome: outcomes[i]}) {
			t.Fatalf("row %d: %+v", i, report.Results[i])
		}
	}
}

func TestComposeDownDistinguishesFreeAndBusyDaemonLease(t *testing.T) {
	runtimePath := composeRuntime(t)
	ids := []string{"wan2", "wan1"}
	checkComposeDown(t, t.Context(), ids, []string{"already_stopped", "already_stopped"}, 0)
	f, err := os.OpenFile(instancelock.RuntimeLockPath(runtimePath), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	checkComposeDown(t, t.Context(), ids, []string{"not_dispatched", "not_dispatched"}, 2)
}

func TestComposeDownCancelWithFourInFlight(t *testing.T) {
	runtimePath := composeRuntime(t)
	root, err := os.MkdirTemp("/tmp", "compose-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	t.Setenv("XDG_RUNTIME_DIR", root)
	t.Setenv("FLATPAK_ID", "")
	listener, err := unixsocket.Listen(runtimePath)
	if err != nil {
		t.Fatal(err)
	}
	host, stop := context.WithTimeout(t.Context(), 5*time.Second)
	var clients sync.WaitGroup
	defer func() {
		stop()
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
		clients.Wait()
	}()
	info := contract.RuntimeInfo{SchemaVersion: 1, Endpoint: "ws://127.0.0.1:1/ipc", UnixSocket: listener.Addr().String(), Token: strings.Repeat("a", 64), PID: os.Getpid(), ProductVersion: "1.0.0", BuildID: "test"}
	raw, err := contract.EncodeRuntimeInfo(info)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runtimePath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	status, err := json.Marshal(contract.StatusResult{Mode: "headless", Status: "running", SessionMode: contract.SessionMulti, ProductVersion: info.ProductVersion, BuildID: info.BuildID, PID: info.PID})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(host)
	defer cancel()
	var pending atomic.Int32
	handler := func(_ context.Context, method string, data json.RawMessage) (json.RawMessage, *contract.Error) {
		if method == contract.MethodDaemonStatus {
			return status, nil
		}
		var id contract.ConfigurationIDPayload
		if method != contract.MethodSessionStopConfiguration || json.Unmarshal(data, &id) != nil {
			t.Errorf("unexpected request %s", method)
			return nil, &contract.Error{Code: contract.ErrorCodeInvalidArgument}
		}
		if id.ConfigurationID == "done" {
			return json.RawMessage(`{"configurationId":"done","outcome":"already_stopped"}`), nil
		}
		// Block all four lanes until the caller returns. The final member must
		// never reach the daemon once the batch has been canceled.
		if pending.Add(1) == 4 {
			cancel()
		}
		<-host.Done()
		return nil, &contract.Error{Code: contract.ErrorCodeMaintenance}
	}
	srv, err := server.NewServer(info.Token, info.BuildID, handler, slog.New(slog.DiscardHandler), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	clients.Go(func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			clients.Go(func() {
				conn, err := transport.AcceptGeneration(host, raw, info.Token, info.BuildID)
				if err != nil {
					t.Error(err)
					return
				}
				srv.ServeLocal(host, conn)
			})
		}
	})
	checkComposeDown(t, ctx, []string{"done", "a", "b", "c", "d", "last"}, []string{
		"already_stopped", "unconfirmed", "unconfirmed", "unconfirmed", "unconfirmed", "not_dispatched",
	}, 5)
	if host.Err() != nil || pending.Load() != 4 {
		t.Fatalf("pending=%d host=%v", pending.Load(), host.Err())
	}
}
