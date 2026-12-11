//go:build sidravia_scm_pipe_probe

package winservice

import (
	"context"
	"encoding/json"
	"flag"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

type runnerProbeResult struct {
	RunnerPID uint32
	ExitCode  int
	TimedOut  bool
}

type runnerProbeReceipt struct {
	RunnerPID          uint32
	WindowStarted      bool
	Stage              string
	DaemonPID          uint32
	NetworkRevision    int
	Failure            string
	LastTransportStage string
	ControllerState    string
}

func TestNativeReadOnlyPipeWindow(t *testing.T) {
	bundle := os.Getenv("SIDRAVIA_TEST_GUI_PIPE_RUNNER")
	bridge := os.Getenv("SIDRAVIA_TEST_GUI_PIPE_BRIDGE")
	if bundle == "" || bridge == "" {
		t.Skip("requires the isolated x64 Windows runner and built Flutter window")
	}
	fixture := newReadOnlyClientFixture(t, nil)
	runner := filepath.Join(fixture.dir, "runner")
	copyReadOnlyRunner(t, bundle, runner)
	copySCMProbeFile(t, bridge, filepath.Join(runner, "sidraviapipeprobe.exe"))
	pid, process := fixture.start(t)
	if err := os.WriteFile(filepath.Join(runner, "expected-pid.txt"), []byte(strconv.FormatUint(uint64(pid), 10)), 0600); err != nil {
		t.Fatal(err)
	}
	runReadOnlyProbeWorker(t, fixture.designated, fixture.dir, fixture.worker, "TestReadOnlyPipeWindowWorker")
	var launch runnerProbeResult
	readRunnerReceipt(t, filepath.Join(fixture.dir, "client", "launch.json"), &launch)
	var receipt runnerProbeReceipt
	receiptPath := filepath.Join(fixture.dir, "client", "runner.json")
	if _, err := os.Stat(receiptPath); err != nil {
		t.Fatalf("Runner exited before its Dart or window evidence: launch=%+v / %v", launch, err)
	}
	readRunnerReceipt(t, receiptPath, &receipt)
	if launch.ExitCode != 0 || launch.RunnerPID != receipt.RunnerPID || !receipt.WindowStarted ||
		receipt.Stage != "ipc_drained" || receipt.DaemonPID != pid || receipt.NetworkRevision != 2 {
		t.Fatalf("normal Flutter window or subscribed state failed: launch=%+v receipt=%+v", launch, receipt)
	}
	fixture.stop(t, process)
	t.Log("runner_window=created flutter_app=normal gui_controller=ready daemon_pid_matches_scm=true state_event=applied ipc_drained=true runner_process=closed")
}

func copyReadOnlyRunner(t *testing.T, source, destination string) {
	t.Helper()
	err := filepath.WalkDir(source, func(path string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, relative)
		if item.IsDir() {
			return os.Mkdir(target, 0700)
		}
		if !item.Type().IsRegular() {
			return fs.ErrInvalid
		}
		copySCMProbeFile(t, path, target)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func readRunnerReceipt(t *testing.T, path string, destination any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, destination); err != nil {
		t.Fatal(err)
	}
}

func TestReadOnlyPipeWindowWorker(t *testing.T) {
	args := flag.Args()
	if len(args) != 1 || !strings.HasPrefix(args[0], "S-1-5-21-") {
		t.Skip("isolated ordinary Flutter window worker")
	}
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil || user.User.Sid.String() != args[0] || token.IsElevated() {
		t.Fatal("unexpected ordinary window caller process identity")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(exe)
	ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
	defer cancel()
	runner := filepath.Join(dir, "runner")
	cmd := exec.CommandContext(ctx, filepath.Join(runner, "Sidravia.exe"))
	cmd.Dir = runner
	result := runnerProbeResult{ExitCode: -1}
	if err := cmd.Start(); err == nil {
		result.RunnerPID = uint32(cmd.Process.Pid)
		_ = cmd.Wait()
		if cmd.ProcessState != nil {
			result.ExitCode = cmd.ProcessState.ExitCode()
		}
		result.TimedOut = ctx.Err() != nil
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "client", "launch.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}
