// The packaged C helper handles the libsecret interaction. Go submits one
// bounded versioned frame over stdin, reads a bounded reply from stdout, and
// owns cancellation and process reaping. Credentials are never command-line
// arguments or environment variables.
package credentialstore

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	productlayout "sidravia/internal/installation/layout"
)

const (
	helperMagic         = "SVCR"
	helperVersion       = 1
	helperHeaderSize    = 10
	helperRead          = 1
	helperPut           = 2
	helperDelete        = 3
	helperUnlock        = 4
	helperWatch         = 5
	helperTimeout       = 3 * time.Second
	helperUnlockTimeout = 22 * time.Second
)

type linuxBackend struct {
	executable string
}

func newBackend(layout productlayout.Layout) Backend {
	return linuxBackend{executable: layout.CredentialHelperPath()}
}

func (backend linuxBackend) Read(ctx context.Context, ref Reference) ([]byte, error) {
	return backend.call(ctx, helperRead, ref, nil)
}

func (backend linuxBackend) Put(ctx context.Context, ref Reference, secret []byte) error {
	_, err := backend.call(ctx, helperPut, ref, secret)
	return err
}

func (backend linuxBackend) Delete(ctx context.Context, ref Reference) error {
	_, err := backend.call(ctx, helperDelete, ref, nil)
	return err
}

func (backend linuxBackend) Unlock(ctx context.Context, ref Reference) error {
	_, err := backend.call(ctx, helperUnlock, ref, nil)
	return err
}

func (backend linuxBackend) WaitForChange(ctx context.Context, ref Reference) error {
	_, err := backend.call(ctx, helperWatch, ref, nil)
	return err
}

func (backend linuxBackend) call(ctx context.Context, opcode byte, ref Reference, secret []byte) ([]byte, error) {
	if err := contextFailure(ctx); err != nil {
		return nil, errors.Join(err, ErrOperationNotStarted)
	}
	if !ref.Valid() || len(secret) > MaxSecretBytes {
		return nil, failure(CodeInvalidRequest)
	}
	if !filepath.IsAbs(backend.executable) {
		return nil, errors.Join(CodeHelperFailure, ErrOperationNotStarted)
	}
	timeout := helperTimeout
	if opcode == helperUnlock || opcode == helperWatch {
		timeout = helperUnlockTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request := make([]byte, helperHeaderSize+len(ref)+len(secret))
	defer clear(request)
	copy(request, helperMagic)
	request[4], request[5] = helperVersion, opcode
	binary.BigEndian.PutUint16(request[6:8], uint16(len(ref)))
	binary.BigEndian.PutUint16(request[8:10], uint16(len(secret)))
	copy(request[helperHeaderSize:], ref)
	copy(request[helperHeaderSize+len(ref):], secret)

	var response helperOutput
	defer clear(response.data[:])
	cmd := exec.CommandContext(ctx, backend.executable)
	cmd.Dir = filepath.Dir(backend.executable)
	cmd.Env = helperEnvironment()
	cmd.Stdin = bytes.NewReader(request)
	cmd.Stdout = &response
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		code := contextFailure(ctx)
		if code == nil {
			code = CodeHelperFailure
		}
		return nil, errors.Join(code, ErrOperationNotStarted)
	}
	if err := cmd.Wait(); err != nil {
		if err := contextFailure(ctx); err != nil {
			if opcode == helperPut {
				_, responseErr := response.decode(opcode)
				if errors.Is(responseErr, ErrOperationNotStarted) {
					return nil, errors.Join(err, ErrOperationNotStarted)
				}
			}
			return nil, err
		}
		return nil, failure(CodeHelperFailure)
	}
	return response.decode(opcode)
}

func helperEnvironment() []string {
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if address == "" {
		// A systemd user service may start without an imported desktop
		// environment. The standard user socket does not require a display.
		address = fmt.Sprintf("unix:path=/run/user/%d/bus", os.Geteuid())
	}
	// The adapter talks only to a local user bus. Do not allow libsecret to
	// autolaunch a bus or select a TCP transport from the inherited environment.
	if strings.Contains(address, ";") ||
		!strings.HasPrefix(address, "unix:path=/") && !strings.HasPrefix(address, "unix:abstract=") {
		address = fmt.Sprintf("unix:path=/run/user/%d/bus", os.Geteuid())
	}
	env := []string{"DBUS_SESSION_BUS_ADDRESS=" + address}
	for _, name := range []string{"HOME", "XDG_RUNTIME_DIR", "XDG_DATA_HOME", "XDG_DATA_DIRS", "XDG_CONFIG_HOME", "XDG_CONFIG_DIRS"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

type helperOutput struct {
	data [helperHeaderSize + MaxSecretBytes]byte
	size int
}

func (out *helperOutput) Write(p []byte) (int, error) {
	n := copy(out.data[out.size:], p)
	out.size += n
	if n != len(p) {
		return n, CodeHelperFailure
	}
	return n, nil
}

func (out *helperOutput) decode(opcode byte) ([]byte, error) {
	if out.size < helperHeaderSize || string(out.data[:4]) != helperMagic || out.data[4] != helperVersion {
		return nil, CodeHelperFailure
	}
	status := out.data[5]
	refSize := binary.BigEndian.Uint16(out.data[6:8])
	payloadSize := int(binary.BigEndian.Uint16(out.data[8:10]))
	if refSize != 0 || payloadSize != out.size-helperHeaderSize ||
		payloadSize != 0 && (status != 0 || opcode != helperRead) {
		return nil, CodeHelperFailure
	}
	if status == 0 {
		return slices.Clone(out.data[helperHeaderSize:out.size]), nil
	}
	if opcode == helperPut {
		switch status {
		case 10:
			return nil, errors.Join(CodeUnavailable, ErrOperationNotStarted)
		case 11:
			return nil, errors.Join(CodeTimeout, ErrOperationNotStarted)
		case 12:
			return nil, errors.Join(CodeCanceled, ErrOperationNotStarted)
		}
	}
	codes := [...]Code{
		1: CodeMissing, 2: CodeLocked, 3: CodeUnavailable, 4: CodeNoProvider,
		5: CodeTimeout, 6: CodeCanceled, 7: CodeFailure, 8: CodeInvalidRequest, 9: CodeInsecureTransport,
	}
	if int(status) >= len(codes) {
		return nil, CodeHelperFailure
	}
	return nil, codes[status]
}
