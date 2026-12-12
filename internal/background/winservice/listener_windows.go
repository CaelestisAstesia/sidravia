package winservice

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"sidravia/internal/ipc/transport"
)

const (
	servicePipe     = `\\.\pipe\` + serviceName
	identifyHello   = 0x11
	identifyAccept  = 0x12
	generationBytes = 16
)

// Listener accepts raw local pipes. The endpoint runs Authenticate separately
// for each accepted connection so a stalled hello cannot block the next accept.
type Listener struct {
	raw        net.Listener
	service    *windows.SID
	operator   string
	generation string
	closeOnce  func() error
}

func (l *Listener) Accept() (net.Conn, error) { return l.raw.Accept() }
func (l *Listener) Addr() net.Addr            { return l.raw.Addr() }
func (l *Listener) Close() error              { return l.closeOnce() }

// Listen publishes only after taking exclusive ownership of the pipe name.
func Listen(buildID, productVersion string) (*Listener, error) {
	if buildID == "" || productVersion == "" {
		return nil, errors.New("missing service build identity")
	}
	service, err := serviceIdentity()
	if err != nil {
		return nil, err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	var session uint32
	pid := windows.GetCurrentProcessId()
	if err := windows.ProcessIdToSessionId(pid, &session); err != nil {
		return nil, err
	}
	if session != 0 || !windows.EqualSid(user.User.Sid, service) {
		return nil, ErrAccessDenied
	}
	operator, err := readOperator(service)
	if err != nil {
		return nil, err
	}
	var nonce [generationBytes]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	generation := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(nonce[:])
	data, err := json.Marshal(pipePublication{PID: pid, Generation: generation, BuildID: buildID, ProductVersion: productVersion})
	if err != nil {
		return nil, err
	}
	dacl := fmt.Sprintf("D:P(A;;GA;;;SY)(A;;GA;;;%s)(A;;0x%X;;;%s)", service, pipeClientAccess, operator)
	raw, err := winio.ListenPipe(servicePipe, &winio.PipeConfig{SecurityDescriptor: dacl})
	if err != nil {
		return nil, err
	}
	// The operator could have changed before the first instance was bound.
	// Acquire Runtime only now, even when the new grant has the same SID.
	current, err := readOperator(service)
	if err != nil || current != operator {
		return nil, errors.Join(ErrTransition, err, raw.Close())
	}
	key, err := openProtectedKey(runtimeKey, registry.SET_VALUE, service)
	if err != nil {
		return nil, errors.Join(err, raw.Close())
	}
	if err := key.SetBinaryValue(publicationValue, data); err != nil {
		return nil, errors.Join(err, raw.Close(), key.Close())
	}
	// Unpublish before releasing the pipe name so a replacement cannot
	// publish its own generation between Close and DeleteValue.
	closeOnce := sync.OnceValue(func() error {
		return errors.Join(key.DeleteValue(publicationValue), key.Close(), raw.Close())
	})
	return &Listener{raw: raw, service: service, operator: operator, generation: generation, closeOnce: closeOnce}, nil
}

// Authenticate takes ownership of raw. Cancellation interrupts I/O without
// closing or reusing the handle during the native identity check.
func (l *Listener) Authenticate(ctx context.Context, raw net.Conn) (transport.Connection, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := raw.SetDeadline(deadline); err != nil {
		return nil, errors.Join(err, raw.Close())
	}
	done := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() { done <- raw.SetDeadline(time.Now()) })
	err := l.identify(ctx, raw)
	if !stop() {
		err = errors.Join(err, <-done)
	}
	if err = errors.Join(err, ctx.Err()); err != nil {
		return nil, errors.Join(err, raw.Close())
	}
	if err := raw.SetDeadline(time.Time{}); err != nil {
		return nil, errors.Join(err, raw.Close())
	}
	return transport.Stream(raw), nil
}

func (l *Listener) identify(ctx context.Context, raw net.Conn) error {
	var hello [1]byte
	if _, err := io.ReadFull(raw, hello[:]); err != nil {
		return err
	}
	if hello[0] != identifyHello {
		return ErrAccessDenied
	}
	handle, ok := raw.(interface{ Fd() uintptr })
	if !ok || handle.Fd() == 0 {
		return errors.New("accepted pipe handle unavailable")
	}
	if err := verifyPipeCaller(windows.Handle(handle.Fd()), l.service, l.operator); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	reply := append([]byte{identifyAccept}, l.generation...)
	if n, err := raw.Write(reply); err != nil {
		return err
	} else if n != len(reply) {
		return io.ErrShortWrite
	}
	return nil
}
