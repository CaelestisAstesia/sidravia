package winservice

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"github.com/coder/websocket"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"sidravia/internal/ipc/contract"
	ipcserver "sidravia/internal/ipc/server"
)

const (
	probeHTTPAuthority = "sidravia-test.invalid"
	probeHTTPBuild     = "fixture"
	// The existing server requires a nonempty header. This public fixture
	// constant has no authority outside this test binary and is not a secret.
	probeHTTPHeader = "public-read-only-fixture"
)

func TestNativeSCMPipeHTTP(t *testing.T) {
	if os.Getenv("SIDRAVIA_TEST_TEMP_SCM_PIPE_HTTP") != "1" {
		t.Skip("requires the isolated Windows x64 administrator runner")
	}
	manager := connectSCMProbe(t)
	designated := newSCMProbeAccount(t)
	fixture := newPipeCallerFixture(t, manager, designated.sid, "", "TestSCMPipeHTTPWorker")

	first := fixture.start(t)
	old, oldStream := fixture.pipeHTTPConnect(t, designated)
	defer oldStream.Close()
	defer old.CloseNow()
	fixture.observe(t, designated.sid, 0)

	readCtx, cancelRead := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelRead()
	readDone := make(chan error, 1)
	go func() {
		_, _, err := old.Read(readCtx)
		readDone <- err
	}()
	fixture.stop(t, first)
	select {
	case err := <-readDone:
		if err == nil || readCtx.Err() != nil {
			t.Fatalf("old upgraded IPC did not terminate from service shutdown: %v", err)
		}
	case <-readCtx.Done():
		t.Fatal("old upgraded IPC remained open after SCM stopped")
	}
	// The product Go IPC client explicitly closes on a transport read error.
	// Match that ownership path before asserting physical handle release.
	if err := old.CloseNow(); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Fatalf("close disconnected WebSocket: %v", err)
	}
	if _, err := windows.GetFileType(oldStream.handle); !errors.Is(err, windows.ERROR_INVALID_HANDLE) {
		t.Fatalf("closing the upgraded IPC did not release the old pipe handle: %v", err)
	}

	second := fixture.start(t)
	fresh, freshStream := fixture.pipeHTTPConnect(t, designated)
	defer freshStream.Close()
	defer fresh.CloseNow()
	fixture.observe(t, designated.sid, 0)
	fixture.stop(t, second)
	t.Log("ipc=typed_daemon.status listener=go_winio_byte_pipe same_handle=one_http_dial old_websocket_after_stop=closed fresh_generation=typed_status")
}

func (fixture pipeCallerFixture) pipeHTTPConnect(t *testing.T, client scmProbeAccount) (*websocket.Conn, *pipeStreamProbe) {
	t.Helper()
	var stream *pipeStreamProbe
	var peerPID uint32
	runAsSCMProbeAccount(t, client, func() {
		manager := openSCMForProbe(t)
		defer windows.CloseServiceHandle(manager)
		service := openSCMServiceForProbe(t, manager, fixture.service.Name, windows.SERVICE_QUERY_STATUS)
		defer service.Close()
		before, err := service.Query()
		if err != nil || before.State != svc.Running || before.ProcessId == 0 {
			t.Fatalf("SCM before opening the status pipe: %v", err)
		}
		var pipe windows.Handle
		deadline := time.Now().Add(3 * time.Second)
		for {
			pipe, err = openAccessProbePipe(fixture.service.Name, clientPipeRights)
			if !errors.Is(err, windows.ERROR_PIPE_BUSY) || time.Now().After(deadline) {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		stream = openPipeStreamProbe(t, pipe)
		t.Cleanup(func() { stream.Close() })
		if err := windows.GetNamedPipeServerProcessId(pipe, &peerPID); err != nil {
			t.Fatal(err)
		}
		after, err := service.Query()
		if err != nil || after.State != svc.Running || before.ProcessId != peerPID || after.ProcessId != peerPID {
			t.Fatalf("status pipe disagreed with both SCM observations: %v", err)
		}
		if err := stream.setDeadline(time.Now().Add(4 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := stream.transfer(handshakeHello, true); err != nil {
			t.Fatal(err)
		}
		if err := stream.transfer(handshakeAccepted, false); err != nil {
			t.Fatal(err)
		}
		if err := stream.setDeadline(time.Time{}); err != nil {
			t.Fatal(err)
		}
	})

	var dialCount atomic.Int32
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if network != "tcp" || addr != probeHTTPAuthority+":80" || dialCount.Add(1) != 1 {
				return nil, errors.New("unexpected network authority or repeated dial for the status probe")
			}
			return pipeHTTPConn{stream}, nil
		},
	}
	defer transport.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	header := make(http.Header)
	header.Set("Sidravia-Build-ID", probeHTTPBuild)
	header.Set("Authorization", "Bearer "+probeHTTPHeader)
	conn, _, err := websocket.Dial(ctx, "ws://"+probeHTTPAuthority+"/ipc", &websocket.DialOptions{
		HTTPClient: &http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errors.New("the status probe forbids HTTP redirection")
			},
		},
		HTTPHeader: header,
	})
	if err != nil {
		t.Fatalf("upgrade existing IPC handler on the inspected stream: %v", err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	req, err := json.Marshal(contract.Request{
		Kind: string(contract.KindRequest), ID: "probe-status",
		Method: contract.MethodDaemonStatus, Payload: json.RawMessage("{}"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Write(ctx, websocket.MessageText, req); err != nil {
		t.Fatal(err)
	}
	kind, data, err := conn.Read(ctx)
	if err != nil || kind != websocket.MessageText {
		t.Fatalf("read status response: %v", err)
	}
	response, err := contract.DecodeResponse(data)
	if err != nil || !response.OK || response.ID != "probe-status" {
		t.Fatalf("decode existing IPC response: %v", err)
	}
	var status contract.StatusResult
	if err := json.Unmarshal(response.Result, &status); err != nil {
		t.Fatal(err)
	}
	if status.PID != int(peerPID) || status.Status != "running" || status.Mode != "service" ||
		status.BuildID != probeHTTPBuild || status.SessionMode != contract.SessionSingle || dialCount.Load() != 1 {
		t.Fatal("typed status did not describe the inspected running service on exactly one dial")
	}
	t.Log("status=typed_pid_matches_scm held_pipe=single_http_dial")
	return conn, stream
}

type pipeHTTPConn struct{ *pipeStreamProbe }

var _ net.Conn = pipeHTTPConn{}

func (conn pipeHTTPConn) SetDeadline(deadline time.Time) error { return conn.setDeadline(deadline) }
func (conn pipeHTTPConn) LocalAddr() net.Addr                  { return pipeHTTPAddr("client") }
func (conn pipeHTTPConn) RemoteAddr() net.Addr                 { return pipeHTTPAddr("service") }

type pipeHTTPAddr string

func (addr pipeHTTPAddr) Network() string { return "pipe" }
func (addr pipeHTTPAddr) String() string  { return string(addr) }

func TestSCMPipeHTTPWorker(t *testing.T) {
	args := flag.Args()
	if len(args) != 3 || !strings.HasPrefix(args[0], probePrefix) {
		t.Skip("isolated virtual-service HTTP probe")
	}
	if err := Run(args[0], func(ctx context.Context, ready func()) error {
		return servePipeHTTPProbe(ctx, ready, args[0], args[1])
	}); err != nil {
		t.Fatal(err)
	}
}

func servePipeHTTPProbe(ctx context.Context, ready func(), name, designatedSID string) error {
	serviceSID, _, _, err := windows.LookupSID("", "NT SERVICE\\"+name)
	if err != nil {
		return err
	}
	effective, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !windows.EqualSid(effective.User.Sid, serviceSID) {
		return errors.New("HTTP probe has unexpected virtual service identity")
	}
	path := `\\.\pipe\` + name
	dacl := fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;%s)(A;;0x%X;;;%s)", serviceSID, clientPipeRights, designatedSID)
	listener, err := winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: dacl})
	if err != nil {
		return fmt.Errorf("start byte pipe listener: %w", err)
	}
	defer listener.Close()
	trusted := &pipeHTTPListener{Listener: listener, clientSID: designatedSID, serviceSID: serviceSID}
	status, err := contract.MarshalStatusResult(contract.StatusResult{
		SessionMode: contract.SessionSingle, BuildID: probeHTTPBuild, PID: os.Getpid(),
		Status: "running", Mode: "service", ProductVersion: "fixture",
	})
	if err != nil {
		return err
	}
	ipc, err := ipcserver.NewServer(probeHTTPHeader, probeHTTPBuild,
		func(_ context.Context, method string, payload json.RawMessage) (json.RawMessage, *contract.Error) {
			if method != contract.MethodDaemonStatus || string(payload) != "{}" {
				return nil, &contract.Error{Code: "method_not_found", Message: "not available in read-only probe"}
			}
			return status, nil
		}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	if err != nil {
		return err
	}
	httpServer := &http.Server{Handler: ipc, ReadHeaderTimeout: 4 * time.Second}
	serveDone := make(chan error, 1)
	go func() { serveDone <- httpServer.Serve(trusted) }()
	ready()
	select {
	case err := <-serveDone:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	stopErr := errors.Join(ipc.Shutdown(shutdown), httpServer.Shutdown(shutdown))
	select {
	case err := <-serveDone:
		if !errors.Is(err, http.ErrServerClosed) {
			stopErr = errors.Join(stopErr, err)
		}
		return stopErr
	case <-shutdown.Done():
		return errors.Join(stopErr, shutdown.Err())
	}
}

type pipeHTTPListener struct {
	net.Listener
	clientSID  string
	serviceSID *windows.SID
}

func (listener *pipeHTTPListener) Accept() (net.Conn, error) {
	conn, err := listener.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if err := listener.identify(conn); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func (listener *pipeHTTPListener) identify(conn net.Conn) error {
	handle, ok := conn.(interface{ Fd() uintptr })
	if !ok || handle.Fd() == 0 {
		return errors.New("v0.6.4 accepted byte pipe does not expose a native handle")
	}
	deadline := time.Now().Add(3 * time.Second)
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	var hello [1]byte
	if _, err := io.ReadFull(conn, hello[:]); err != nil {
		return err
	}
	if hello[0] != handshakeHello {
		return errors.New("unexpected HTTP pipe identification hello")
	}
	caller, level, err := identifyPipeProbeCaller(windows.Handle(handle.Fd()), listener.serviceSID)
	if err != nil {
		return err
	}
	if caller != listener.clientSID {
		return errors.New("HTTP pipe identification caller did not match")
	}
	observation := pipeCallerObservation{CallerSID: caller, Level: level, Reverted: true}
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &observation.Session); err != nil {
		return err
	}
	if err := savePipeCallerObservation(observation); err != nil {
		return err
	}
	if n, err := conn.Write([]byte{handshakeAccepted}); err != nil || n != 1 {
		return errors.Join(io.ErrShortWrite, err)
	}
	return conn.SetDeadline(time.Time{})
}
