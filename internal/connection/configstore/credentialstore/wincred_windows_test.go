package credentialstore

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsCredentialWLayout(t *testing.T) {
	var credential credentialW
	pointerBytes := unsafe.Sizeof(credential.targetName)
	if pointerBytes == 8 {
		if unsafe.Sizeof(credential) != 80 ||
			unsafe.Offsetof(credential.targetName) != 8 ||
			unsafe.Offsetof(credential.credentialBlobSize) != 32 ||
			unsafe.Offsetof(credential.credentialBlob) != 40 ||
			unsafe.Offsetof(credential.persist) != 48 ||
			unsafe.Offsetof(credential.userName) != 72 {
			t.Fatal("unexpected 64-bit CREDENTIALW layout")
		}
		return
	}
	if unsafe.Sizeof(credential) != 52 ||
		unsafe.Offsetof(credential.targetName) != 8 ||
		unsafe.Offsetof(credential.credentialBlobSize) != 24 ||
		unsafe.Offsetof(credential.credentialBlob) != 28 ||
		unsafe.Offsetof(credential.persist) != 32 ||
		unsafe.Offsetof(credential.userName) != 48 {
		t.Fatal("unexpected 32-bit CREDENTIALW layout")
	}
}

func TestWindowsCredentialTargetRejectsInvalidReference(t *testing.T) {
	const valid Reference = "0123456789abcdef0123456789abcdef"
	target, err := windowsCredentialTarget(t.Context(), valid)
	if err != nil || windows.UTF16PtrToString(target) != "Sidravia/ConfigurationCredential/"+string(valid) {
		t.Fatal("wrong application credential target")
	}
	if target, err := windowsCredentialTarget(t.Context(), "test/other"); target != nil || err == nil {
		t.Fatal("invalid reference resolved to a Windows credential target")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if target, err := windowsCredentialTarget(ctx, valid); target != nil || !errors.Is(err, CodeCanceled) {
		t.Fatal("canceled context resolved to a Windows credential target")
	}
}

func TestWindowsCredentialErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		input error
		code  Code
	}{
		{windows.ERROR_NOT_FOUND, CodeMissing},
		{windows.ERROR_NO_SUCH_LOGON_SESSION, CodeUnavailable},
		{windows.ERROR_TIMEOUT, CodeTimeout},
		{windows.ERROR_CANCELLED, CodeCanceled},
		{windows.ERROR_ACCESS_DENIED, CodeFailure},
		{errors.New("private status detail"), CodeFailure},
	} {
		got := windowsCredentialFailure(tc.input)
		if !errors.Is(got, tc.code) {
			t.Fatalf("Windows credential failure did not report %s", tc.code)
		}
	}
}

func TestWindowsCredentialBlobIsCopiedAndBounded(t *testing.T) {
	original := []byte{1, 0, 255}
	credential := credentialW{credentialBlobSize: uint32(len(original)), credentialBlob: &original[0]}
	blob, err := copyWindowsCredentialBlob(&credential)
	if err != nil || !bytes.Equal(blob, []byte{1, 0, 255}) || !bytes.Equal(original, []byte{0, 0, 0}) {
		t.Fatal("raw credential bytes were not copied and cleared")
	}

	if blob, err = copyWindowsCredentialBlob(&credentialW{}); err != nil || len(blob) != 0 {
		t.Fatal("an empty credential blob must be accepted")
	}
	for _, malformed := range []credentialW{
		{credentialBlobSize: 1},
		{credentialBlobSize: MaxSecretBytes + 1, credentialBlob: &original[0]},
	} {
		if blob, err = copyWindowsCredentialBlob(&malformed); blob != nil || err == nil {
			t.Fatal("malformed credential blob was accepted")
		}
	}
}
