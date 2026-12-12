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
	"golang.org/x/sys/windows/registry"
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
		if round > 0 {
			checkStalePipeGeneration(t, fixture, pid, previous.Generation)
		}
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
					return verifyServicePipe(ctx, ctrl, expected, readProbePublication)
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

// Model PID reuse without racing the Windows PID allocator. Only the isolated
// administrator fixture can replace the publication; the caller remains ordinary.
func checkStalePipeGeneration(t *testing.T, fixture readOnlyClientFixture, pid uint32, old string) {
	t.Helper()
	current, err := readProbePublication()
	if err != nil || current.PID != pid || old == current.Generation {
		t.Fatalf("unexpected test generation: %v", err)
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, probeRegistry+`\Runtime`, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	write := func(value ProbePublication) {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := key.SetBinaryValue("Publication", data); err != nil {
			t.Fatal(err)
		}
	}
	stale := current
	stale.Generation = old
	defer write(current)
	write(stale)
	runAsSCMProbeAccount(t, fixture.designated, func() {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		target, ok, err := FindReadOnlyPipe()
		if err != nil || !ok {
			t.Fatalf("registration unavailable: %v", err)
		}
		conn, _, err := target.Dial(ctx, current.BuildID, current.ProductVersion)
		if conn != nil {
			conn.Close()
			t.Fatal("accepted stale generation with matching PID")
		}
		if !errors.Is(err, errProbeGenerationMismatch) {
			t.Fatalf("expected generation conflict: %v", err)
		}
		t.Log("same_pid_stale_generation_rejected=true")
	})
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
