//go:build sidravia_scm_pipe_probe

package winservice

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"sidravia/internal/background/servicecontrol"
)

type nativeGUIProbeResult struct {
	PID          uint32
	Mode         string
	Subscription string
	Released     bool
}

func TestNativeReadOnlyPipeGUI(t *testing.T) {
	client := os.Getenv("SIDRAVIA_TEST_GUI_PIPE_CLIENT")
	bridge := os.Getenv("SIDRAVIA_TEST_GUI_PIPE_BRIDGE")
	if client == "" || bridge == "" {
		t.Skip("requires the isolated x64 Windows runner and its compiled Dart client")
	}
	fixture := newReadOnlyClientFixture(t, map[string]string{
		"sidravia_gui_pipe_probe.exe": client,
		"sidraviapipeprobe.exe":       bridge,
	})
	var previous ProbePublication
	for round := range 2 {
		pid, process := fixture.start(t)
		runAsSCMProbeAccount(t, fixture.designated, func() {
			ctrl, err := NewController(fixture.service.Name)
			if err != nil {
				t.Fatal(err)
			}
			current, err := readProbePublication()
			if err != nil || current.PID != pid {
				t.Fatalf("read current publication: %v", err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			// A stop by registration cannot safely undo a particular generation.
			confirm := func(expected ProbePublication) error {
				return servicecontrol.ConfirmStart(ctx, func(ctx context.Context) error {
					return verifyReadOnlyPipe(ctx, ctrl, expected)
				}, nil)
			}
			if round > 0 {
				if previous.Generation == current.Generation {
					t.Fatal("service reused a generation")
				}
				if err := confirm(previous); !errors.Is(err, ErrTransition) {
					t.Fatalf("stale publication: %v", err)
				}
				t.Log("previous_generation_rejected=true")
			}
			if err := confirm(current); err != nil {
				t.Fatalf("current publication: %v", err)
			}
			previous = current
		})
		runReadOnlyProbeWorker(t, fixture.designated, fixture.dir, fixture.worker, "TestReadOnlyPipeGUIWorker")
		data, err := os.ReadFile(filepath.Join(fixture.dir, "client", "gui-result.json"))
		if err != nil {
			t.Fatal(err)
		}
		var result nativeGUIProbeResult
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatalf("read the normal Flutter client's native receipt: %v / %q", err, data)
		}
		if result.PID != pid || result.Mode != "windows_service" ||
			result.Subscription != "session_removed" || !result.Released {
			t.Fatalf("unexpected Flutter client's typed result: %+v", result)
		}
		fixture.stop(t, process)
	}
	t.Log("flutter_message_client=typed_status state_event=session_removed subscription_closed=true bridge_joined=true ordinary_sid=verified scm_generations=2")
}

func TestReadOnlyPipeGUIWorker(t *testing.T) {
	args := flag.Args()
	if len(args) != 1 || !strings.HasPrefix(args[0], "S-1-5-21-") {
		t.Skip("isolated ordinary Flutter client runner")
	}
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil || user.User.Sid.String() != args[0] || token.IsElevated() {
		t.Fatal("unexpected ordinary Flutter caller process identity")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(exe)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "sidravia_gui_pipe_probe.exe"))
	output, runErr := cmd.CombinedOutput()
	path := filepath.Join(dir, "client", "gui-result.json")
	if err := os.WriteFile(path, output, 0600); err != nil {
		t.Fatal(err)
	}
	if runErr != nil && len(output) == 0 {
		t.Fatalf("run the native Dart client: %v", runErr)
	}
	// The parent inspects the complete JSON or diagnostic captured from
	// the real client. An absent JSON assertion fails even if a child exited.
}
