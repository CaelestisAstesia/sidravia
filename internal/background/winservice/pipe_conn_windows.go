package winservice

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// ownPipe consumes a verified, overlapped client handle even on failure.
// Reopening by name would lose the binding to the observed server process.
func ownPipe(handle windows.Handle) (net.Conn, error) {
	file, err := winio.NewOpenFile(handle)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("attach Windows pipe stream: %w", err), windows.CloseHandle(handle))
	}
	// NewOpenFile promises only io.ReadWriteCloser. Require deadlines before
	// handing the stream to the handshake and HTTP transport.
	stream, ok := file.(pipeStream)
	if !ok {
		return nil, errors.Join(errors.New("Windows pipe stream does not support deadlines"), file.Close())
	}
	// go-winio lets subsequent Close calls return while cancellation is still
	// in progress. Both context cancellation and transport teardown must wait.
	return &pipeConn{pipeStream: stream, closeOnce: sync.OnceValue(stream.Close)}, nil
}

type pipeStream interface {
	io.ReadWriteCloser
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

type pipeConn struct {
	pipeStream
	closeOnce func() error
}

func (c *pipeConn) SetDeadline(deadline time.Time) error {
	return errors.Join(c.SetReadDeadline(deadline), c.SetWriteDeadline(deadline))
}

func (c *pipeConn) Close() error       { return c.closeOnce() }
func (*pipeConn) LocalAddr() net.Addr  { return pipeAddr("client") }
func (*pipeConn) RemoteAddr() net.Addr { return pipeAddr("service") }

type pipeAddr string

func (pipeAddr) Network() string  { return "pipe" }
func (a pipeAddr) String() string { return string(a) }
