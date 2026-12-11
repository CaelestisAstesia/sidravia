//go:build sidravia_scm_pipe_probe

package winservice

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

type scmProbeAccount struct {
	sid      string
	token    windows.Token
	username *uint16
	password []uint16
}

var scmAccessAdvapi = windows.NewLazySystemDLL("advapi32.dll")

var scmAccessNetAPI = windows.NewLazySystemDLL("netapi32.dll")

// userInfo1 is the Windows USER_INFO_1 structure used by NetUserAdd.
type userInfo1 struct {
	name, password    *uint16
	passwordAge, priv uint32
	homeDir, comment  *uint16
	flags             uint32
	scriptPath        *uint16
}

func newSCMProbeAccount(t *testing.T) scmProbeAccount {
	t.Helper()
	name := "SdrProbe" + rand.Text()[:10]
	username, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := windows.UTF16FromString(rand.Text() + "t!9")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clear(secret) })
	const userPrivilege = 1
	const userScript = 1
	info := userInfo1{name: username, password: &secret[0], priv: userPrivilege, flags: userScript}
	var param uint32
	status, _, _ := scmAccessNetAPI.NewProc("NetUserAdd").Call(0, 1, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&param)))
	if status != 0 {
		t.Fatalf("create isolated local account: status=%d param=%d", status, param)
	}
	t.Cleanup(func() {
		status, _, _ := scmAccessNetAPI.NewProc("NetUserDel").Call(0, uintptr(unsafe.Pointer(username)))
		if status != 0 {
			t.Errorf("remove isolated local account: status=%d", status)
		}
	})
	addSCMUsersGroup(t, name)

	domain, err := windows.UTF16PtrFromString(".")
	if err != nil {
		t.Fatal(err)
	}
	const interactiveLogon = 2
	var token windows.Token
	ok, _, callErr := scmAccessAdvapi.NewProc("LogonUserW").Call(uintptr(unsafe.Pointer(username)),
		uintptr(unsafe.Pointer(domain)), uintptr(unsafe.Pointer(&secret[0])), interactiveLogon, 0, uintptr(unsafe.Pointer(&token)))
	runtime.KeepAlive(secret)
	if ok == 0 {
		t.Fatalf("log on with the isolated account: %v", callErr)
	}
	t.Cleanup(func() {
		if err := token.Close(); err != nil {
			t.Error(err)
		}
	})
	user, err := token.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return scmProbeAccount{sid: user.User.Sid.String(), token: token, username: username, password: secret}
}

func addSCMUsersGroup(t *testing.T, name string) {
	t.Helper()
	user, _, _, err := windows.LookupSID("", name)
	if err != nil {
		t.Fatal(err)
	}
	users, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		t.Fatal(err)
	}
	group, _, _, err := users.LookupAccount("")
	if err != nil {
		t.Fatal(err)
	}
	groupWide, err := windows.UTF16PtrFromString(group)
	if err != nil {
		t.Fatal(err)
	}
	// Level 0 expects one LOCALGROUP_MEMBERS_INFO_0 instance containing the SID.
	status, _, _ := scmAccessNetAPI.NewProc("NetLocalGroupAddMembers").Call(0, uintptr(unsafe.Pointer(groupWide)),
		0, uintptr(unsafe.Pointer(&user)), 1)
	if status != 0 && status != uintptr(windows.ERROR_MEMBER_IN_ALIAS) {
		t.Fatalf("prepare standard Users membership: status=%d", status)
	}
}

func runAsSCMProbeAccount(t *testing.T, account scmProbeAccount, operation func()) {
	t.Helper()
	runtime.LockOSThread()
	ok, _, callErr := scmAccessAdvapi.NewProc("ImpersonateLoggedOnUser").Call(uintptr(account.token))
	if ok == 0 {
		runtime.UnlockOSThread()
		t.Fatal(callErr)
	}
	defer func() {
		if err := windows.RevertToSelf(); err != nil {
			t.Fatalf("revert isolated account impersonation: %v", err)
		}
		runtime.UnlockOSThread()
	}()
	effective := windows.GetCurrentThreadEffectiveToken()
	user, err := effective.GetTokenUser()
	if err != nil || user.User.Sid.String() != account.sid {
		t.Fatalf("unexpected effective account or token read failure: %v", err)
	}
	groups, err := effective.GetTokenGroups()
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range groups.AllGroups() {
		if group.Attributes&windows.SE_GROUP_ENABLED != 0 && group.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
			t.Fatal("test account has enabled administrator membership")
		}
	}
	operation()
}

func identifyPipeProbeCaller(pipe windows.Handle, serviceSID *windows.SID) (string, uint32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ok, _, err := scmAccessAdvapi.NewProc("ImpersonateNamedPipeClient").Call(uintptr(pipe))
	if ok == 0 {
		return "", 0, fmt.Errorf("identify the last message's pipe caller: %w", err)
	}
	sid, level, queryErr := queryPipeProbeThreadToken()
	if err := windows.RevertToSelf(); err != nil {
		// We cannot reuse this native thread or continue serving if Windows
		// failed to restore the process identity.
		os.Exit(65)
	}
	if queryErr != nil {
		return "", 0, queryErr
	}
	var token windows.Token
	if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &token); !errors.Is(err, windows.ERROR_NO_TOKEN) {
		if err == nil {
			token.Close()
		}
		return "", 0, errors.New("thread still has an impersonation token after reversion")
	}
	effectiveUser, err := windows.GetCurrentThreadEffectiveToken().GetTokenUser()
	if err != nil || !windows.EqualSid(effectiveUser.User.Sid, serviceSID) {
		return "", 0, errors.New("service identity was not restored on the locked thread")
	}
	if level != windows.SecurityIdentification {
		return "", 0, fmt.Errorf("expected SecurityIdentification token, got %d", level)
	}
	return sid, level, nil
}

func queryPipeProbeThreadToken() (sid string, level uint32, resultErr error) {
	var token windows.Token
	if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY, true, &token); err != nil {
		return "", 0, err
	}
	defer func() { resultErr = errors.Join(resultErr, token.Close()) }()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", 0, err
	}
	var returned uint32
	if err := windows.GetTokenInformation(token, windows.TokenImpersonationLevel,
		(*byte)(unsafe.Pointer(&level)), uint32(unsafe.Sizeof(level)), &returned); err != nil {
		return "", 0, err
	}
	return user.User.Sid.String(), level, nil
}
