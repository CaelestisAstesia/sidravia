//go:build sidravia_scm_pipe_probe

package winservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	// This key is reserved for the disposable native probe. A released binary
	// does not compile this transport or consult this key.
	probeRegistry       = `SOFTWARE\SidraviaReadOnlyPipeProbe`
	probeServicePrefix  = "SidraviaSCMTest-"
	readOnlyPipeAccess  = 0x00100083
	probeGenerationSize = 26
	probeIdentifyHello  = 0x11
	probeIdentifyAccept = 0x12
)

var errProbeGenerationMismatch = fmt.Errorf("pipe generation differs from publication: %w", ErrTransition)

type ProbePublication struct {
	PID            uint32
	Generation     string
	BuildID        string
	ProductVersion string
}

// ReadOnlyPipeTarget identifies a fixed, administrator-provisioned test
// service. The endpoint name is derived from this service registration.
type ReadOnlyPipeTarget struct{ name string }

func FindReadOnlyPipe() (target ReadOnlyPipeTarget, registered bool, err error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, probeRegistry+`\Registration`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return target, false, nil
	}
	if err != nil {
		return target, true, err
	}
	defer key.Close()
	name, _, err := key.GetStringValue("ServiceName")
	suffix, ok := strings.CutPrefix(name, probeServicePrefix)
	if err != nil || !ok || len(suffix) != 26 || strings.ContainsFunc(suffix, func(c rune) bool {
		return !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7')
	}) {
		return target, true, errors.New("invalid protected read-only service record")
	}
	return ReadOnlyPipeTarget{name: name}, true, nil
}

func readProbePublication() (ProbePublication, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, probeRegistry+`\Runtime`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ProbePublication{}, err
	}
	defer key.Close()
	data, _, err := key.GetBinaryValue("Publication")
	if err != nil {
		return ProbePublication{}, err
	}
	var value ProbePublication
	if len(data) > 256 || json.Unmarshal(data, &value) != nil || value.PID == 0 || len(value.Generation) != probeGenerationSize || value.BuildID == "" || value.ProductVersion == "" {
		return ProbePublication{}, errors.New("invalid protected pipe publication")
	}
	return value, nil
}

// Dial keeps the verified native handle for the hello and all subsequent
// stream traffic. This read-only probe does not establish a credential channel.
func (target ReadOnlyPipeTarget) Dial(ctx context.Context, buildID, productVersion string) (net.Conn, ProbePublication, error) {
	controller, err := NewController(target.name)
	if err != nil {
		return nil, ProbePublication{}, err
	}
	before, err := controller.Status(ctx)
	if err != nil {
		return nil, ProbePublication{}, err
	}
	if before.State != StateRunning || before.PID == 0 {
		return nil, ProbePublication{}, ErrTransition
	}
	expected, err := readProbePublication()
	if err != nil {
		return nil, ProbePublication{}, err
	}
	if expected.PID != before.PID || expected.BuildID != buildID || expected.ProductVersion != productVersion {
		return nil, ProbePublication{}, errors.New("service and protected pipe publication disagree")
	}

	path, err := windows.UTF16PtrFromString(`\\.\pipe\` + target.name)
	if err != nil {
		return nil, ProbePublication{}, err
	}
	var handle windows.Handle
	for {
		if err := ctx.Err(); err != nil {
			return nil, ProbePublication{}, err
		}
		handle, err = windows.CreateFile(path, readOnlyPipeAccess, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ProbePublication{}, ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
	}
	if err != nil {
		return nil, ProbePublication{}, err
	}
	var peer uint32
	if err := windows.GetNamedPipeServerProcessId(handle, &peer); err != nil || peer != before.PID {
		windows.CloseHandle(handle)
		return nil, ProbePublication{}, errors.New("pipe and observed service process disagree")
	}
	conn, err := ownProbePipe(handle)
	if err != nil {
		return nil, ProbePublication{}, err
	}
	connected := false
	defer func() {
		if !connected {
			conn.Close()
		}
	}()
	if err := verifyReadOnlyPipe(ctx, controller, expected); err != nil {
		return nil, ProbePublication{}, err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return nil, ProbePublication{}, errors.New("read-only pipe handshake requires a deadline")
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, ProbePublication{}, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if n, err := conn.Write([]byte{probeIdentifyHello}); n != 1 || err != nil {
		return nil, ProbePublication{}, errors.Join(io.ErrShortWrite, err)
	}
	var hello [1 + probeGenerationSize]byte
	if _, err := io.ReadFull(conn, hello[:]); err != nil {
		return nil, ProbePublication{}, err
	}
	if hello[0] != probeIdentifyAccept {
		return nil, ProbePublication{}, errors.New("service did not accept the identified local caller")
	}
	if err := verifyReadOnlyPipe(ctx, controller, expected); err != nil {
		return nil, ProbePublication{}, err
	}
	// The registry may still describe a previous process with the same PID.
	if string(hello[1:]) != expected.Generation {
		return nil, ProbePublication{}, errProbeGenerationMismatch
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, ProbePublication{}, err
	}
	if !stop() {
		return nil, ProbePublication{}, ctx.Err()
	}
	connected = true
	return conn, expected, nil
}

func verifyReadOnlyPipe(ctx context.Context, controller Controller, expected ProbePublication) error {
	after, err := controller.Status(ctx)
	if err != nil {
		return err
	}
	active, err := readProbePublication()
	if err != nil {
		return err
	}
	if after.State != StateRunning || after.PID != expected.PID || active != expected {
		return fmt.Errorf("service or protected publication changed during inspection: %w", ErrTransition)
	}
	return ctx.Err()
}

type readOnlyProbeFile interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

type readOnlyProbeConn struct {
	readOnlyProbeFile
	once sync.Once
	err  error
}

func ownProbePipe(handle windows.Handle) (*readOnlyProbeConn, error) {
	file, err := winio.NewOpenFile(handle)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("attach Windows pipe stream: %w", err), windows.CloseHandle(handle))
	}
	stream, ok := file.(readOnlyProbeFile)
	if !ok {
		return nil, errors.Join(errors.New("pinned pipe stream does not support deadlines"), file.Close())
	}
	return &readOnlyProbeConn{readOnlyProbeFile: stream}, nil
}

func (conn *readOnlyProbeConn) SetDeadline(deadline time.Time) error {
	return errors.Join(conn.SetReadDeadline(deadline), conn.SetWriteDeadline(deadline))
}

func (conn *readOnlyProbeConn) Close() error {
	conn.once.Do(func() { conn.err = conn.readOnlyProbeFile.Close() })
	return conn.err
}

func (conn *readOnlyProbeConn) LocalAddr() net.Addr  { return readOnlyProbeAddr("client") }
func (conn *readOnlyProbeConn) RemoteAddr() net.Addr { return readOnlyProbeAddr("service") }

type readOnlyProbeAddr string

func (addr readOnlyProbeAddr) Network() string { return "pipe" }
func (addr readOnlyProbeAddr) String() string  { return string(addr) }
