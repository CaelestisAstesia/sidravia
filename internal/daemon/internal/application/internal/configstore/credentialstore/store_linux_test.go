package credentialstore

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	productlayout "sidravia/internal/installation/layout"
)

const testReference Reference = "1422357944389afcd251ff947613144f"

func TestHelperResponseValidatesVersionStatusAndPayload(t *testing.T) {
	frame := func(version, status byte, refLength, payloadLength uint16, payload []byte) []byte {
		header := []byte{'S', 'V', 'C', 'R', version, status, 0, 0, 0, 0}
		binary.BigEndian.PutUint16(header[6:8], refLength)
		binary.BigEndian.PutUint16(header[8:10], payloadLength)
		return append(header, payload...)
	}
	for _, tc := range []struct {
		name    string
		frame   []byte
		op      byte
		want    []byte
		wantErr error
	}{
		{"binary read", frame(1, 0, 0, 2, []byte{0, 255}), helperRead, []byte{0, 255}, nil},
		{"missing", frame(1, 1, 0, 0, nil), helperRead, nil, CodeMissing},
		{"locked", frame(1, 2, 0, 0, nil), helperRead, nil, CodeLocked},
		{"unavailable", frame(1, 3, 0, 0, nil), helperRead, nil, CodeUnavailable},
		{"no provider", frame(1, 4, 0, 0, nil), helperPut, nil, CodeNoProvider},
		{"timeout", frame(1, 5, 0, 0, nil), helperPut, nil, CodeTimeout},
		{"cancel", frame(1, 6, 0, 0, nil), helperUnlock, nil, CodeCanceled},
		{"plain transport", frame(1, 9, 0, 0, nil), helperRead, nil, CodeInsecureTransport},
		{"bad version", frame(2, 0, 0, 0, nil), helperRead, nil, CodeHelperFailure},
		{"unknown status", frame(1, 13, 0, 0, nil), helperRead, nil, CodeHelperFailure},
		{"known undispatched write", frame(1, 10, 0, 0, nil), helperPut, nil, ErrOperationNotStarted},
		{"undispatched timeout", frame(1, 11, 0, 0, nil), helperPut, nil, CodeTimeout},
		{"undispatched cancellation", frame(1, 12, 0, 0, nil), helperPut, nil, CodeCanceled},
		{"unexpected undispatched write", frame(1, 10, 0, 0, nil), helperRead, nil, CodeHelperFailure},
		{"bad ref size", frame(1, 0, 1, 0, nil), helperRead, nil, CodeHelperFailure},
		{"payload on write", frame(1, 0, 0, 1, []byte{1}), helperPut, nil, CodeHelperFailure},
		{"payload on failure", frame(1, 1, 0, 1, []byte{1}), helperRead, nil, CodeHelperFailure},
		{"trailing payload", frame(1, 0, 0, 0, []byte{1}), helperRead, nil, CodeHelperFailure},
		{"truncated payload", frame(1, 0, 0, 1, nil), helperRead, nil, CodeHelperFailure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out helperOutput
			if _, err := out.Write(tc.frame); err != nil {
				t.Fatal(err)
			}
			got, err := out.decode(tc.op)
			if !bytes.Equal(got, tc.want) || !errors.Is(err, tc.wantErr) {
				t.Fatalf("read %d bytes and %v, want %d bytes and %v", len(got), err, len(tc.want), tc.wantErr)
			}
			if tc.op == helperPut && tc.frame[5] >= 10 && tc.frame[5] <= 12 &&
				!errors.Is(err, ErrOperationNotStarted) {
				t.Fatalf("helper lost proof that the write was not submitted: %v", err)
			}
		})
	}
	var out helperOutput
	if _, err := out.Write(make([]byte, helperHeaderSize+MaxSecretBytes+1)); !errors.Is(err, CodeHelperFailure) {
		t.Fatalf("unbounded helper output: %v", err)
	}
}

func TestHelperProcessUsesPrivateLayoutAndWaitsOnCancellation(t *testing.T) {
	layout := productlayout.Layout{ExecutableDirectory: t.TempDir()}
	backend := New(layout)
	ctx := context.Background()
	if _, err := backend.Read(ctx, testReference); !errors.Is(err, CodeHelperFailure) || !errors.Is(err, ErrOperationNotStarted) {
		t.Fatalf("missing executable mapped to %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helper := layout.CredentialHelperPath()
	if err := os.MkdirAll(filepath.Dir(helper), 0o700); err != nil {
		t.Fatal(err)
	}
	source, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	dst, err := os.OpenFile(helper, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, source); err != nil {
		dst.Close()
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:abstract=sidravia-credential-test")
	t.Setenv("SIDRAVIA_TEST_SECRET_MARKER", "must stay in parent")
	if data, err := backend.Read(ctx, testReference); err != nil || !bytes.Equal(data, []byte{0, 255}) {
		t.Fatalf("private process returned %d bytes with %v", len(data), err)
	}
	expiry, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	if err := backend.Unlock(expiry, testReference); !errors.Is(err, CodeTimeout) {
		t.Fatalf("canceled helper result: %v", err)
	}
}

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "sidravia-credential-helper" {
		emulateCredentialHelper()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func emulateCredentialHelper() {
	data, err := io.ReadAll(io.LimitReader(os.Stdin, helperHeaderSize+32+MaxSecretBytes+1))
	if err != nil || len(data) != helperHeaderSize+32 || string(data[:4]) != helperMagic ||
		data[4] != helperVersion || string(data[helperHeaderSize:]) != string(testReference) ||
		len(os.Args) != 1 || os.Getenv("SIDRAVIA_TEST_SECRET_MARKER") != "" {
		os.Exit(2)
	}
	if data[5] == helperUnlock {
		time.Sleep(10 * time.Second)
		os.Exit(2)
	}
	_, _ = os.Stdout.Write([]byte{'S', 'V', 'C', 'R', 1, 0, 0, 0, 0, 2, 0, 255})
}
