package winservice

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var impersonateNamedPipeClient = windows.NewLazySystemDLL("advapi32.dll").NewProc("ImpersonateNamedPipeClient")

// verifyPipeCaller checks the last message read on this server handle. The
// caller must keep the handle open and exclude other reads from the initial
// non-secret handshake through verification. expectedClient is a canonical SID.
func verifyPipeCaller(pipe windows.Handle, serviceSID *windows.SID, expectedClient string) error {
	if serviceSID == nil || !serviceSID.IsValid() || expectedClient == "" {
		return errors.New("missing or invalid pipe identity")
	}
	expected, err := windows.StringToSid(expectedClient)
	if err != nil {
		return fmt.Errorf("parse designated pipe caller SID: %w", err)
	}
	if err := impersonateNamedPipeClient.Find(); err != nil {
		return err
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ok, _, err := impersonateNamedPipeClient.Call(uintptr(pipe))
	if ok == 0 {
		return fmt.Errorf("identify pipe caller: %w", err)
	}
	user, queryErr := pipeCallerUser()
	// Never release a thread with an untrusted token to the Go scheduler.
	if windows.RevertToSelf() != nil {
		os.Exit(serviceFailureExitCode)
	}
	var token windows.Token
	if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &token); !errors.Is(err, windows.ERROR_NO_TOKEN) {
		if err == nil {
			token.Close()
			os.Exit(serviceFailureExitCode)
		}
		return fmt.Errorf("verify thread token removal: %w", err)
	}
	effective, err := windows.GetCurrentThreadEffectiveToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("verify service identity: %w", err)
	}
	if !windows.EqualSid(effective.User.Sid, serviceSID) {
		os.Exit(serviceFailureExitCode)
	}
	if queryErr != nil {
		return queryErr
	}
	if !windows.EqualSid(user.User.Sid, expected) {
		return fmt.Errorf("pipe caller did not match the designated SID: %w", ErrAccessDenied)
	}
	return nil
}

func pipeCallerUser() (_ *windows.Tokenuser, resultErr error) {
	var token windows.Token
	if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &token); err != nil {
		return nil, fmt.Errorf("open pipe caller token: %w", err)
	}
	defer func() { resultErr = errors.Join(resultErr, token.Close()) }()
	var level, returned uint32
	if err := windows.GetTokenInformation(token, windows.TokenImpersonationLevel,
		(*byte)(unsafe.Pointer(&level)), uint32(unsafe.Sizeof(level)), &returned); err != nil {
		return nil, fmt.Errorf("query pipe caller impersonation level: %w", err)
	}
	if returned != uint32(unsafe.Sizeof(level)) || level != windows.SecurityIdentification {
		return nil, errors.New("pipe caller requires SecurityIdentification")
	}
	return token.GetTokenUser()
}
