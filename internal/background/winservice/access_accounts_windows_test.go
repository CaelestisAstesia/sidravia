package winservice

import (
	"context"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type scmProbeAccount struct {
	sid   string
	token windows.Token
}

var scmAccessAdvapi = windows.NewLazySystemDLL("advapi32.dll")

func newSCMProbeAccount(t *testing.T) scmProbeAccount {
	t.Helper()
	name := "SdrProbe" + rand.Text()[:10]
	password := rand.Text() + "t!9"
	const create = `
$ErrorActionPreference = 'Stop'
$secret = ConvertTo-SecureString ([Console]::ReadLine()) -AsPlainText -Force
New-LocalUser -Name $env:SIDRAVIA_TEST_USER -Password $secret -PasswordNeverExpires | Out-Null
`
	if err := runAccountCommand(name, create, strings.NewReader(password+"\n")); err != nil {
		t.Fatalf("create isolated local account: %v", err)
	}
	t.Cleanup(func() {
		const remove = "$ErrorActionPreference = 'Stop'; Remove-LocalUser -Name $env:SIDRAVIA_TEST_USER"
		if err := runAccountCommand(name, remove, nil); err != nil {
			t.Errorf("remove isolated local account: %v", err)
		}
	})
	const usersGroup = `
$ErrorActionPreference = 'Stop'
$user = Get-LocalUser -Name $env:SIDRAVIA_TEST_USER
$group = Get-LocalGroup -SID 'S-1-5-32-545'
if (-not (Get-LocalGroupMember -Group $group | Where-Object { $_.SID -eq $user.SID })) {
    Add-LocalGroupMember -Group $group -Member $user
}
`
	if err := runAccountCommand(name, usersGroup, nil); err != nil {
		t.Fatalf("prepare standard Users membership: %v", err)
	}

	username, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	domain, err := windows.UTF16PtrFromString(".")
	if err != nil {
		t.Fatal(err)
	}
	secret, err := windows.UTF16FromString(password)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(secret)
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
	return scmProbeAccount{sid: user.User.Sid.String(), token: token}
}

func runAccountCommand(name, script string, stdin *strings.Reader) error {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, filepath.Join(systemDir, "WindowsPowerShell", "v1.0", "powershell.exe"),
		"-NoProfile", "-NonInteractive", "-Command", script)
	command.Env = append(os.Environ(), "SIDRAVIA_TEST_USER="+name)
	if stdin != nil {
		command.Stdin = stdin
	}
	return command.Run()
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
