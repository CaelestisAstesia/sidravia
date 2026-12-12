package winservice

import (
	"context"
	"encoding/base32"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"golang.org/x/sys/windows"
)

// GENERIC_WRITE also grants FILE_CREATE_PIPE_INSTANCE. Clients must never
// acquire that right on the service pipe.
const pipeClientAccess = windows.SYNCHRONIZE | windows.FILE_READ_DATA | windows.FILE_WRITE_DATA | windows.FILE_READ_ATTRIBUTES

var errPipeGenerationMismatch = fmt.Errorf("pipe generation differs from publication: %w", ErrTransition)

type pipePublication struct {
	PID            uint32
	Generation     string
	BuildID        string
	ProductVersion string
}

type pipeHandshake struct {
	hello, accept  byte
	generationSize int
}

// dialServicePipe uses a trusted service name and a fresh protected publication
// on each observation. The handshake confirms a generation, not a secure channel.
func dialServicePipe(ctx context.Context, name, buildID, productVersion string, read func() (pipePublication, error), handshake pipeHandshake) (net.Conn, pipePublication, error) {
	if ctx == nil {
		return nil, pipePublication{}, errors.New("service pipe requires a context")
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return nil, pipePublication{}, errors.New("service pipe handshake requires a deadline")
	}
	controller, err := NewController(name)
	if err != nil {
		return nil, pipePublication{}, err
	}
	before, err := controller.Status(ctx)
	if err != nil {
		return nil, pipePublication{}, err
	}
	if before.State != StateRunning || before.PID == 0 {
		return nil, pipePublication{}, ErrTransition
	}
	expected, err := read()
	if err != nil {
		return nil, pipePublication{}, err
	}
	if expected.PID != before.PID || buildID == "" || expected.BuildID != buildID ||
		productVersion == "" || expected.ProductVersion != productVersion ||
		handshake.generationSize <= 0 || len(expected.Generation) != handshake.generationSize {
		return nil, pipePublication{}, errors.New("service and protected pipe publication disagree")
	}
	conn, err := openServicePipe(ctx, name, before.PID)
	if err != nil {
		return nil, pipePublication{}, err
	}

	confirm := func() error { return verifyServicePipe(ctx, controller, expected, read) }
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	err = handshake.exchange(conn, deadline, expected.Generation, confirm)
	if !stop() || err != nil || ctx.Err() != nil {
		// Close waits for a concurrent cancellation to finish before returning.
		return nil, pipePublication{}, errors.Join(err, ctx.Err(), conn.Close())
	}
	return conn, expected, nil
}

func openServicePipe(ctx context.Context, name string, pid uint32) (net.Conn, error) {
	path, err := windows.UTF16PtrFromString(`\\.\pipe\` + name)
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		handle, err := windows.CreateFile(path, pipeClientAccess, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if errors.Is(err, windows.ERROR_PIPE_BUSY) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(15 * time.Millisecond):
				continue
			}
		}
		if err != nil {
			return nil, fmt.Errorf("open service pipe: %w", err)
		}
		var peer uint32
		if err := windows.GetNamedPipeServerProcessId(handle, &peer); err != nil {
			return nil, errors.Join(fmt.Errorf("query service pipe process: %w", err), windows.CloseHandle(handle))
		}
		if peer != pid {
			return nil, errors.Join(fmt.Errorf("pipe and observed service process disagree: %w", ErrTransition), windows.CloseHandle(handle))
		}
		return ownPipe(handle)
	}
}

func (h pipeHandshake) exchange(conn net.Conn, deadline time.Time, generation string, confirm func() error) error {
	if err := confirm(); err != nil {
		return err
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	if n, err := conn.Write([]byte{h.hello}); err != nil {
		return err
	} else if n != 1 {
		return io.ErrShortWrite
	}
	reply := make([]byte, 1+h.generationSize)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return err
	}
	if reply[0] != h.accept {
		return errors.New("service did not accept the identified local caller")
	}
	if err := confirm(); err != nil {
		return err
	}
	// The publication may still describe a previous process with the same PID.
	if string(reply[1:]) != generation {
		return errPipeGenerationMismatch
	}
	return conn.SetDeadline(time.Time{})
}

func verifyServicePipe(ctx context.Context, controller Controller, expected pipePublication, read func() (pipePublication, error)) error {
	after, err := controller.Status(ctx)
	if err != nil {
		return err
	}
	active, err := read()
	if err != nil {
		return err
	}
	if after.State != StateRunning || after.PID != expected.PID || active != expected {
		return fmt.Errorf("service or protected publication changed during inspection: %w", ErrTransition)
	}
	return ctx.Err()
}

// Peer is the service instance verified on the returned pipe handle.
type Peer struct {
	PID        uint32
	Generation string
}

// DialStream confirms the registered local operator and the live service
// generation. The caller owns the connected stream on success.
func DialStream(ctx context.Context, buildID, productVersion string) (net.Conn, Peer, error) {
	service, err := serviceIdentity()
	if err != nil {
		return nil, Peer{}, err
	}
	operator, err := readOperator(service)
	if err != nil {
		return nil, Peer{}, err
	}
	user, err := windows.GetCurrentThreadEffectiveToken().GetTokenUser()
	if err != nil {
		return nil, Peer{}, err
	}
	if user.User.Sid.String() != operator {
		return nil, Peer{}, ErrAccessDenied
	}
	read := func() (pipePublication, error) { return readPublication(service) }
	h := pipeHandshake{hello: identifyHello, accept: identifyAccept, generationSize: base32.StdEncoding.WithPadding(base32.NoPadding).EncodedLen(generationBytes)}
	conn, publication, err := dialServicePipe(ctx, serviceName, buildID, productVersion, read, h)
	if err != nil {
		return nil, Peer{}, err
	}
	return conn, Peer{PID: publication.PID, Generation: publication.Generation}, nil
}
