//go:build sidravia_scm_pipe_probe

package winservice

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"sidravia/internal/ipc/contract"
	ipcserver "sidravia/internal/ipc/server"
	"sidravia/internal/ipc/transport"
)

const (
	nativeCTLProbeBuild   = "windows-pipe-ctl-probe"
	nativeCTLProbeVersion = "0.8.0-probe"
	nativeCTLProbeEvent   = "session-of-readonly-pipe-probe"
)

func TestReadOnlyPipeServiceWorker(t *testing.T) {
	args := flag.Args()
	if len(args) != 2 || !strings.HasPrefix(args[0], probePrefix) {
		t.Skip("isolated ordinary CTL worker service")
	}
	if err := Run(args[0], func(ctx context.Context, ready func()) error {
		return runReadOnlyProbeServer(ctx, ready, args[0], args[1])
	}); err != nil {
		t.Fatal(err)
	}
}

func runReadOnlyProbeServer(ctx context.Context, ready func(), name, expectedClient string) error {
	serviceSID, _, _, err := windows.LookupSID("", "NT SERVICE\\"+name)
	if err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !windows.EqualSid(user.User.Sid, serviceSID) {
		return errors.New("CTl probe service identity mismatch")
	}
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil || session != 0 {
		return errors.New("CTL probe worker not in Session 0")
	}
	dacl := fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;%s)(A;;0x%X;;;%s)", serviceSID, readOnlyPipeAccess, expectedClient)
	listener, err := winio.ListenPipe(`\\.\pipe\`+name, &winio.PipeConfig{SecurityDescriptor: dacl})
	if err != nil {
		return err
	}
	defer listener.Close()
	ipc, err := readonlyProbeIPC()
	if err != nil {
		return err
	}
	runtimeKey, err := registry.OpenKey(registry.LOCAL_MACHINE, probeRegistry+`\Runtime`, registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer runtimeKey.Close()
	generation := rand.Text()
	publication, err := json.Marshal(ProbePublication{PID: windows.GetCurrentProcessId(), Generation: generation, BuildID: nativeCTLProbeBuild, ProductVersion: nativeCTLProbeVersion})
	if err != nil {
		return err
	}
	if err := runtimeKey.SetBinaryValue("Publication", publication); err != nil {
		return err
	}

	trusted := &readonlyProbeListener{Listener: listener, generation: generation, expectedClient: expectedClient, serviceSID: serviceSID}
	var workers sync.WaitGroup
	done := make(chan error, 1)
	go func() {
		for {
			conn, err := trusted.Accept()
			if err != nil {
				done <- err
				return
			}
			workers.Go(func() { ipc.ServeLocal(ctx, transport.Stream(conn)) })
		}
	}()
	ready()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	closeErr := trusted.Close()
	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) {
			closeErr = errors.Join(closeErr, err)
		}
	case <-stop.Done():
		return errors.Join(closeErr, stop.Err())
	}
	shutdownErr := ipc.Shutdown(stop)
	workers.Wait()
	return errors.Join(closeErr, shutdownErr, runtimeKey.DeleteValue("Publication"))
}

func readonlyProbeIPC() (*ipcserver.Server, error) {
	status, err := contract.MarshalStatusResult(contract.StatusResult{
		PID: os.Getpid(), Mode: contract.DaemonModeWindowsService, Status: "running",
		ProductVersion: nativeCTLProbeVersion, BuildID: nativeCTLProbeBuild, SessionMode: contract.SessionSingle,
	})
	if err != nil {
		return nil, err
	}
	return ipcserver.NewServer("unused-by-local-probe", nativeCTLProbeBuild,
		func(_ context.Context, method string, payload json.RawMessage) (json.RawMessage, *contract.Error) {
			if string(payload) == "{}" {
				switch method {
				case contract.MethodDaemonStatus:
					return status, nil
				case contract.MethodDaemonIssues:
					return json.RawMessage(`{"revision":0,"issues":[]}`), nil
				case contract.MethodProfileList:
					return json.RawMessage(`{"profiles":[]}`), nil
				case contract.MethodConfigurationList:
					return json.RawMessage(`{"storageProtection":"protected","configurations":[]}`), nil
				case "update.status":
					return json.RawMessage(`{"schemaVersion":1,"phase":"idle","interactive":false,"intent":{}}`), nil
				}
			}
			return nil, &contract.Error{Code: "unknown_method", Message: "read-only CTL probe"}
		}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, readonlyProbeState{})
}

type readonlyProbeListener struct {
	net.Listener
	generation     string
	expectedClient string
	serviceSID     *windows.SID
}

func (l *readonlyProbeListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if err := l.identify(conn); err == nil {
			return conn, nil
		}
		conn.Close()
	}
}

func (l *readonlyProbeListener) identify(conn net.Conn) error {
	handle, ok := conn.(interface{ Fd() uintptr })
	if !ok || handle.Fd() == 0 {
		return errors.New("pipe does not expose its accepted native handle")
	}
	if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	var hello [1]byte
	if _, err := io.ReadFull(conn, hello[:]); err != nil {
		return err
	}
	if hello[0] != probeIdentifyHello {
		return errors.New("unexpected read-only identification message")
	}
	// Verify both decisions on the message just read, without widening the pipe ACL.
	pipe := windows.Handle(handle.Fd())
	if err := verifyPipeCaller(pipe, l.serviceSID, l.serviceSID.String()); !errors.Is(err, ErrAccessDenied) {
		return errors.New("expected the incorrect caller SID to be rejected")
	}
	if err := verifyPipeCaller(pipe, l.serviceSID, l.expectedClient); err != nil {
		return err
	}
	reply := append([]byte{probeIdentifyAccept}, l.generation...)
	if n, err := conn.Write(reply); n != len(reply) || err != nil {
		return errors.Join(io.ErrShortWrite, err)
	}
	return conn.SetDeadline(time.Time{})
}

type readonlyProbeState struct{}

func (readonlyProbeState) SubscribeStateEvents(context.Context) (contract.StateBootstrap, contract.StateEventStream, error) {
	return contract.StateBootstrap{
		Sessions: contract.SessionListResult{Sessions: []contract.SessionResult{}, CleanupRequiredSessionIDs: []string{}},
		Network:  contract.NetworkInterfacesResult{Interfaces: []contract.NetworkInterfaceResult{}},
	}, &readonlyProbeEventStream{closed: make(chan struct{})}, nil
}

type readonlyProbeEventStream struct {
	sent   int
	once   sync.Once
	closed chan struct{}
}

func (s *readonlyProbeEventStream) Next(ctx context.Context) (contract.StateEvent, error) {
	switch s.sent {
	case 0:
		s.sent++
		return contract.StateEvent{
			Method:         contract.EventMethodSessionRemoved,
			SessionRemoved: &contract.SessionRemovedPayload{SessionID: nativeCTLProbeEvent, Revision: 1},
		}, nil
	case 1:
		s.sent++
		observed := "2026-12-11T00:00:00Z"
		return contract.StateEvent{Method: contract.EventMethodNetworkChanged,
			NetworkChanged: &contract.NetworkInterfacesResult{
				Available: true, Revision: 2, ObservedAt: &observed, Interfaces: []contract.NetworkInterfaceResult{},
			}}, nil
	}
	select {
	case <-s.closed:
		return contract.StateEvent{}, io.EOF
	case <-ctx.Done():
		return contract.StateEvent{}, ctx.Err()
	}
}

func (s *readonlyProbeEventStream) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}
