package credentialstore

import (
	"context"
	"errors"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	productlayout "sidravia/internal/installation/layout"
)

const (
	windowsCredentialTargetPrefix = "Sidravia/ConfigurationCredential/"
	credTypeGeneric               = 1
	credPersistLocalMachine       = 2
)

var (
	credentialDLL = windows.NewLazySystemDLL("advapi32.dll")
	credReadW     = credentialDLL.NewProc("CredReadW")
	credWriteW    = credentialDLL.NewProc("CredWriteW")
	credDeleteW   = credentialDLL.NewProc("CredDeleteW")
	credFree      = credentialDLL.NewProc("CredFree")
)

// credentialW matches the Win32 CREDENTIALW layout. Attributes is opaque here
// because Sidravia only stores its application-defined Generic blob.
type credentialW struct {
	flags              uint32
	typ                uint32
	targetName         *uint16
	comment            *uint16
	lastWritten        windows.Filetime
	credentialBlobSize uint32
	credentialBlob     *byte
	persist            uint32
	attributeCount     uint32
	attributes         unsafe.Pointer
	targetAlias        *uint16
	userName           *uint16
}

type windowsBackend struct{}

func newBackend(productlayout.Layout) Backend {
	return windowsBackend{}
}

// WinCred works on the current logon session and is synchronous. Check
// cancellation before starting it, then return its actual result so a write
// that finished during cancellation is not mistaken for an uncommitted write.
func (windowsBackend) Read(ctx context.Context, ref Reference) ([]byte, error) {
	target, err := windowsCredentialTarget(ctx, ref)
	if err != nil {
		return nil, err
	}
	if credReadW.Find() != nil || credFree.Find() != nil {
		return nil, failure(CodeFailure)
	}
	var credential *credentialW
	result, _, callErr := syscall.SyscallN(credReadW.Addr(), uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&credential)))
	if uint32(result) == 0 {
		return nil, windowsCredentialFailure(callErr)
	}
	if credential == nil {
		return nil, failure(CodeFailure)
	}
	defer func() {
		syscall.SyscallN(credFree.Addr(), uintptr(unsafe.Pointer(credential)))
	}()
	return copyWindowsCredentialBlob(credential)
}

func (windowsBackend) Put(ctx context.Context, ref Reference, secret []byte) error {
	target, err := windowsCredentialTarget(ctx, ref)
	if err != nil {
		return err
	}
	if len(secret) > MaxSecretBytes {
		return failure(CodeInvalidRequest)
	}
	if credWriteW.Find() != nil {
		return failure(CodeFailure)
	}
	credential := credentialW{
		typ:                credTypeGeneric,
		targetName:         target,
		credentialBlobSize: uint32(len(secret)),
		persist:            credPersistLocalMachine,
	}
	if len(secret) != 0 {
		credential.credentialBlob = &secret[0]
	}
	result, _, callErr := syscall.SyscallN(credWriteW.Addr(), uintptr(unsafe.Pointer(&credential)), 0)
	runtime.KeepAlive(secret)
	if uint32(result) == 0 {
		return windowsCredentialFailure(callErr)
	}
	return nil
}

func (windowsBackend) Delete(ctx context.Context, ref Reference) error {
	target, err := windowsCredentialTarget(ctx, ref)
	if err != nil {
		return err
	}
	if credDeleteW.Find() != nil {
		return failure(CodeFailure)
	}
	result, _, callErr := syscall.SyscallN(credDeleteW.Addr(), uintptr(unsafe.Pointer(target)), credTypeGeneric, 0)
	if uint32(result) == 0 {
		return windowsCredentialFailure(callErr)
	}
	return nil
}

func (windowsBackend) Unlock(ctx context.Context, ref Reference) error {
	if err := contextFailure(ctx); err != nil {
		return err
	}
	if !ref.valid() {
		return failure(CodeInvalidRequest)
	}
	return failure(CodeUnsupported)
}

func windowsCredentialTarget(ctx context.Context, ref Reference) (*uint16, error) {
	if err := contextFailure(ctx); err != nil {
		return nil, err
	}
	if !ref.valid() {
		return nil, failure(CodeInvalidRequest)
	}
	target, err := windows.UTF16PtrFromString(windowsCredentialTargetPrefix + string(ref))
	if err != nil {
		return nil, failure(CodeInvalidRequest)
	}
	return target, nil
}

func copyWindowsCredentialBlob(credential *credentialW) ([]byte, error) {
	size := credential.credentialBlobSize
	switch {
	case size == 0:
		return []byte{}, nil
	case size > MaxSecretBytes || credential.credentialBlob == nil:
		return nil, failure(CodeFailure)
	default:
		// The blob is a pointer into the CredRead allocation. Copy before
		// CredFree and clear the native copy while it is still owned here.
		blob := unsafe.Slice(credential.credentialBlob, size)
		secret := make([]byte, size)
		copy(secret, blob)
		clear(blob)
		return secret, nil
	}
}

func windowsCredentialFailure(err error) error {
	switch {
	case errors.Is(err, windows.ERROR_NOT_FOUND):
		return failure(CodeMissing)
	case errors.Is(err, windows.ERROR_NO_SUCH_LOGON_SESSION):
		return failure(CodeUnavailable)
	case errors.Is(err, windows.ERROR_TIMEOUT):
		return failure(CodeTimeout)
	case errors.Is(err, windows.ERROR_CANCELLED):
		return failure(CodeCanceled)
	default:
		return failure(CodeFailure)
	}
}
