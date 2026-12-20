// Package userpipe owns the local, per-generation Windows application pipe.
// The SCM service has its own registration and caller authorization.
package userpipe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"sidravia/internal/ipc/transport"
)

const prefix = `\\.\pipe\Sidravia.User.`

// Generation is public. The secret token never appears in a pipe name or argv.
func Generation(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func Listen(sid, token string) (net.Listener, error) {
	if sid == "" || token == "" {
		return nil, errors.New("missing application pipe identity")
	}
	return winio.ListenPipe(prefix+Generation(token), &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + sid + ")"})
}

// Dial returns the authenticated byte stream for both CTL and the GUI relay.
func Dial(ctx context.Context, token, build string, pid int) (net.Conn, error) {
	if token == "" || build == "" || pid <= 0 || int(uint32(pid)) != pid {
		return nil, errors.New("invalid application generation")
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	// GENERIC_WRITE would also allow a client to create additional instances.
	const access = windows.SYNCHRONIZE | windows.FILE_READ_DATA | windows.FILE_WRITE_DATA | windows.FILE_READ_ATTRIBUTES
	raw, err := winio.DialPipeAccess(ctx, prefix+Generation(token), access)
	if err != nil {
		return nil, err
	}
	handle, ok := raw.(interface{ Fd() uintptr })
	if !ok {
		return nil, errors.Join(errors.New("missing pipe handle"), raw.Close())
	}
	var server uint32
	if err := windows.GetNamedPipeServerProcessId(windows.Handle(handle.Fd()), &server); err != nil || server != uint32(pid) {
		return nil, errors.Join(errors.New("unexpected application pipe process"), err, raw.Close())
	}
	if err := transport.VerifyGeneration(ctx, raw, token, build); err != nil {
		return nil, errors.Join(err, raw.Close())
	}
	return raw, nil
}
