package winservice

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"sidravia/internal/connection/configstore/credentialstore"
)

func runOrdinaryCredentialProbe(t *testing.T, account scmProbeAccount, ref credentialstore.Reference) credentialProbeResult {
	t.Helper()
	root, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	name := probePrefix + rand.Text()
	dir := filepath.Join(root, name)
	baseDACL := "D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)"
	createSCMTestDirectory(t, dir, baseDACL+"(A;OICI;0x1200A9;;;"+account.sid+")")
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove ordinary credential fixture directory: %v", err)
		}
	})
	createSCMTestDirectory(t, filepath.Join(dir, "result"), baseDACL+"(A;OICI;FA;;;"+account.sid+")")
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "reader.exe")
	copySCMProbeFile(t, source, exe)
	writeCredentialRequest(t, dir, credentialProbeRequest{Action: "observe", Reference: ref, AccountSID: account.sid})

	app, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		t.Fatal(err)
	}
	workingDir, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	command, err := windows.UTF16FromString(windows.ComposeCommandLine([]string{exe, "-test.run=^TestOrdinaryCredentialWorker$", "--", name}))
	if err != nil {
		t.Fatal(err)
	}
	var process windows.ProcessInformation
	startup := windows.StartupInfo{}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	const logonWithProfile = 1
	ok, _, callErr := scmAccessAdvapi.NewProc("CreateProcessWithTokenW").Call(uintptr(account.token),
		logonWithProfile, uintptr(unsafe.Pointer(app)), uintptr(unsafe.Pointer(&command[0])), windows.CREATE_NO_WINDOW,
		0, uintptr(unsafe.Pointer(workingDir)), uintptr(unsafe.Pointer(&startup)), uintptr(unsafe.Pointer(&process)))
	if ok == 0 {
		t.Fatalf("start independent ordinary-account credential reader: %v", callErr)
	}
	defer windows.CloseHandle(process.Process)
	defer windows.CloseHandle(process.Thread)

	status, err := windows.WaitForSingleObject(process.Process, 15_000)
	if err != nil || status != windows.WAIT_OBJECT_0 {
		t.Errorf("credential reader did not finish: wait=%d / %v", status, err)
		if err := windows.TerminateProcess(process.Process, 1); err != nil {
			t.Errorf("stop the owned credential reader: %v", err)
		}
	}
	if err := waitProbeProcessExit(process.Process); err != nil {
		t.Fatal(err)
	}
	result := readCredentialProbe(t, dir)
	if result.ProcessID != process.ProcessId || !result.UserMatches || result.AdminEnabled {
		t.Fatalf("unexpected independent ordinary-account reader identity: %+v", result)
	}
	return result
}

func deleteOrdinaryCredentialProbeProfile(t *testing.T, account scmProbeAccount) {
	t.Helper()
	id, err := windows.UTF16PtrFromString(account.sid)
	if err != nil {
		t.Error(err)
		return
	}
	ok, _, callErr := windows.NewLazySystemDLL("userenv.dll").NewProc("DeleteProfileW").Call(uintptr(unsafe.Pointer(id)), 0, 0)
	if ok == 0 && !errors.Is(callErr, windows.ERROR_FILE_NOT_FOUND) && !errors.Is(callErr, windows.ERROR_PATH_NOT_FOUND) {
		t.Errorf("delete ordinary credential probe profile: %v", callErr)
	}
}

func TestOrdinaryCredentialWorker(t *testing.T) {
	args := flag.Args()
	if len(args) != 1 || !strings.HasPrefix(args[0], probePrefix) {
		t.Skip("isolated ordinary credential fixture")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := observeCredentialFixture(context.Background(), filepath.Dir(executable)); err != nil {
		t.Fatal(err)
	}
}
