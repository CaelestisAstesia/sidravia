package winservice

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"sidravia/internal/connection/configstore/credentialstore"
	productlayout "sidravia/internal/installation/layout"
)

type credentialProbeRequest struct {
	Action     string
	Reference  credentialstore.Reference
	AccountSID string
	ServiceSID string
	Restricted bool
}

type credentialProbeResult struct {
	Session      uint32
	ProcessID    uint32
	ProcessBirth int64
	UserMatches  bool
	ServiceGroup bool
	Restricted   bool
	AdminEnabled bool
	MaxPersist   uint32
	PersistError uint32
	Read         string
	Write        string
	ReadBack     string
	Delete       string
	AfterDelete  string
}

type credentialProbeService struct {
	service *mgr.Service
	dir     string
	request credentialProbeRequest
}

func TestNativeSCMCredentials(t *testing.T) {
	if os.Getenv("SIDRAVIA_TEST_TEMP_SCM_CREDENTIALS") != "1" {
		t.Skip("requires the isolated Windows x64 administrator runner")
	}
	manager := connectSCMProbe(t)
	virtualOwner := newCredentialProbeService(t, manager, false)
	virtualPeer := newCredentialProbeService(t, manager, false)
	localOwner := newCredentialProbeService(t, manager, true)
	localPeer := newCredentialProbeService(t, manager, true)
	if virtualOwner.request.AccountSID == virtualPeer.request.AccountSID ||
		localOwner.request.AccountSID != localPeer.request.AccountSID ||
		localOwner.request.ServiceSID == localPeer.request.ServiceSID {
		t.Fatal("unexpected account or service SID relationship")
	}
	ordinary := []scmProbeAccount{newSCMProbeAccount(t), newSCMProbeAccount(t)}
	for _, account := range ordinary {
		t.Cleanup(func() { deleteOrdinaryCredentialProbeProfile(t, account) })
	}
	if ordinary[0].sid == ordinary[1].sid {
		t.Fatal("the management and second ordinary account must be distinct")
	}

	for _, candidate := range []struct {
		name          string
		owner         credentialProbeService
		sameKindPeer  credentialProbeService
		otherKindPeer credentialProbeService
	}{
		{"virtual_account", virtualOwner, virtualPeer, localPeer},
		{"restricted_local_service", localOwner, localPeer, virtualPeer},
	} {
		t.Run(candidate.name, func(t *testing.T) {
			var nonce [16]byte
			if _, err := rand.Read(nonce[:]); err != nil {
				t.Fatal(err)
			}
			ref := credentialstore.Reference(hex.EncodeToString(nonce[:]))
			unconfirmed := true
			t.Cleanup(func() {
				if unconfirmed {
					recovery := candidate.owner.run(t, ref, "delete")
					if recovery.AfterDelete != string(credentialstore.CodeMissing) {
						t.Errorf("credential fixture cleanup could not confirm removal: %s", recovery.AfterDelete)
					}
				}
			})

			first := candidate.owner.run(t, ref, "write")
			logCredentialProbe(t, "generation_1", first)
			sameKind := candidate.sameKindPeer.run(t, ref, "observe")
			logCredentialProbe(t, "same_kind_other_service", sameKind)
			otherKind := candidate.otherKindPeer.run(t, ref, "observe")
			logCredentialProbe(t, "other_kind_service", otherKind)
			for i, account := range ordinary {
				logCredentialProbe(t, fmt.Sprintf("ordinary_account_%d", i+1), runOrdinaryCredentialProbe(t, account, ref))
			}
			second := candidate.owner.run(t, ref, "rotate_delete")
			if first.ProcessID == second.ProcessID && first.ProcessBirth == second.ProcessBirth {
				t.Fatal("the credential persistence probe must cross two SCM process generations")
			}
			logCredentialProbe(t, "generation_2", second)
			if second.AfterDelete == string(credentialstore.CodeMissing) ||
				(first.Write == string(credentialstore.CodeUnavailable) && second.Write == string(credentialstore.CodeUnavailable) &&
					second.AfterDelete == string(credentialstore.CodeUnavailable)) {
				unconfirmed = false
			}
		})
	}
}

func logCredentialProbe(t *testing.T, stage string, result credentialProbeResult) {
	t.Helper()
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("credential_probe stage=%s %s", stage, data)
}

func newCredentialProbeService(t *testing.T, manager *mgr.Mgr, restricted bool) credentialProbeService {
	t.Helper()
	name := probePrefix + rand.Text()
	base, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, name)
	exe := filepath.Join(dir, "probe.exe")
	accountName := "NT SERVICE\\" + name
	config := mgr.Config{StartType: mgr.StartManual, ServiceStartName: accountName, SidType: windows.SERVICE_SID_TYPE_UNRESTRICTED}
	if restricted {
		config.ServiceStartName = "NT AUTHORITY\\LocalService"
		config.SidType = windows.SERVICE_SID_TYPE_RESTRICTED
	}

	service, err := manager.CreateService(name, exe, config, "-test.run=^TestSCMCredentialWorker$", "--", name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanSCMProbe(t, manager, service, exe) })
	serviceSID, _, _, err := windows.LookupSID("", accountName)
	if err != nil {
		t.Fatal(err)
	}
	accountSID := serviceSID
	if restricted {
		accountSID, err = windows.CreateWellKnownSid(windows.WinLocalServiceSid)
		if err != nil {
			t.Fatal(err)
		}
	}
	baseDACL := "D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)"
	createSCMTestDirectory(t, dir, baseDACL+fmt.Sprintf("(A;OICI;0x1200A9;;;%s)", serviceSID))
	createSCMTestDirectory(t, filepath.Join(dir, "result"), baseDACL+fmt.Sprintf("(A;OICI;FA;;;%s)", serviceSID))
	source, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	copySCMProbeFile(t, source, exe)
	return credentialProbeService{service: service, dir: dir, request: credentialProbeRequest{
		AccountSID: accountSID.String(), ServiceSID: serviceSID.String(), Restricted: restricted,
	}}
}

func (fixture credentialProbeService) run(t *testing.T, ref credentialstore.Reference, action string) credentialProbeResult {
	t.Helper()
	request := fixture.request
	request.Action, request.Reference = action, ref
	writeCredentialRequest(t, fixture.dir, request)
	if err := fixture.service.Start(); err != nil {
		t.Fatalf("start %s credential fixture: %v", action, err)
	}
	running, err := waitSCMState(fixture.service, svc.Running)
	if err != nil || running.ProcessId == 0 {
		t.Fatalf("credential fixture ready during %s: %+v / %v", action, running, err)
	}
	process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, running.ProcessId)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	result := readCredentialProbe(t, fixture.dir)
	if _, err := fixture.service.Control(svc.Stop); err != nil {
		t.Fatal(err)
	}
	stopped, err := waitSCMState(fixture.service, svc.Stopped)
	if err != nil || stopped.Win32ExitCode != 0 || stopped.ServiceSpecificExitCode != 0 {
		t.Fatalf("credential fixture did not stop cleanly: %+v / %v", stopped, err)
	}
	if err := waitProbeProcessExit(process); err != nil {
		t.Fatal(err)
	}
	if result.ProcessID != running.ProcessId || result.Session != 0 ||
		!result.UserMatches || (request.Restricted && !result.ServiceGroup) || result.Restricted != request.Restricted || result.AdminEnabled {
		t.Fatalf("unexpected credential fixture process identity: %+v", result)
	}
	return result
}

func writeCredentialRequest(t *testing.T, dir string, request credentialProbeRequest) {
	t.Helper()
	payload, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "request.json"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	result := filepath.Join(dir, "result", "observation.json")
	if err := os.Remove(result); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func readCredentialProbe(t *testing.T, dir string) credentialProbeResult {
	t.Helper()
	var result credentialProbeResult
	data, err := os.ReadFile(filepath.Join(dir, "result", "observation.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestSCMCredentialWorker(t *testing.T) {
	args := flag.Args()
	if len(args) != 1 || !strings.HasPrefix(args[0], probePrefix) {
		t.Skip("isolated SCM credential fixture")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := Run(args[0], func(ctx context.Context, ready func()) error {
		if err := observeCredentialFixture(ctx, filepath.Dir(executable)); err != nil {
			return err
		}
		ready()
		<-ctx.Done()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func observeCredentialFixture(ctx context.Context, dir string) error {
	var request credentialProbeRequest
	payload, err := os.ReadFile(filepath.Join(dir, "request.json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(payload, &request); err != nil || !request.Reference.Valid() {
		return errors.New("invalid credential fixture request")
	}
	result, err := credentialFixtureIdentity(request)
	if err != nil {
		return err
	}
	backend := credentialstore.New(productlayout.Layout{})
	initial := sha256.Sum256([]byte("temporary credential probe / first / " + request.Reference))
	rotated := sha256.Sum256([]byte("temporary credential probe / rotated / " + request.Reference))
	switch request.Action {
	case "write":
		result.Write = credentialProbeCode(backend.Put(ctx, request.Reference, initial[:]))
		result.ReadBack = observeCredential(ctx, backend, request.Reference, initial)
	case "observe":
		result.Read = observeCredential(ctx, backend, request.Reference, initial)
	case "rotate_delete":
		result.Read = observeCredential(ctx, backend, request.Reference, initial)
		result.Write = credentialProbeCode(backend.Put(ctx, request.Reference, rotated[:]))
		result.ReadBack = observeCredential(ctx, backend, request.Reference, rotated)
		fallthrough
	case "delete":
		result.Delete = credentialProbeCode(backend.Delete(ctx, request.Reference))
		result.AfterDelete = observeCredential(ctx, backend, request.Reference, rotated)
	default:
		return errors.New("unexpected credential fixture action")
	}
	clear(initial[:])
	clear(rotated[:])
	payload, err = json.Marshal(result)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "result", "observation.json"), payload, 0o600)
}

func observeCredential(ctx context.Context, backend credentialstore.Backend, ref credentialstore.Reference, want [32]byte) string {
	got, err := backend.Read(ctx, ref)
	defer clear(got)
	if err != nil {
		return credentialProbeCode(err)
	}
	if len(got) == len(want) && [32]byte(got) == want {
		return "match"
	}
	return "different"
}

func credentialProbeCode(err error) string {
	if err == nil {
		return "ok"
	}
	var code credentialstore.Code
	if errors.As(err, &code) {
		return string(code)
	}
	return "unexpected_error"
}

func credentialFixtureIdentity(request credentialProbeRequest) (credentialProbeResult, error) {
	result := credentialProbeResult{ProcessID: windows.GetCurrentProcessId()}
	if err := windows.ProcessIdToSessionId(result.ProcessID, &result.Session); err != nil {
		return result, err
	}
	var created, exited, kernel, userTime windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &created, &exited, &kernel, &userTime); err != nil {
		return result, err
	}
	result.ProcessBirth = created.Nanoseconds()
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return result, err
	}
	result.UserMatches = user.User.Sid.String() == request.AccountSID
	groups, err := token.GetTokenGroups()
	if err != nil {
		return result, err
	}
	for _, group := range groups.AllGroups() {
		if group.Attributes&windows.SE_GROUP_ENABLED != 0 {
			result.ServiceGroup = result.ServiceGroup || group.Sid.String() == request.ServiceSID
			result.AdminEnabled = result.AdminEnabled || group.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid)
		}
	}
	if request.ServiceSID != "" {
		result.Restricted, err = hasRestrictedProbeSID(token, request.ServiceSID)
		if err != nil {
			return result, err
		}
	}
	const maximumCredentialTypes = 7
	const genericCredentialType = 1
	var persist [maximumCredentialTypes]uint32
	ok, _, callErr := scmAccessAdvapi.NewProc("CredGetSessionTypes").Call(uintptr(len(persist)), uintptr(unsafe.Pointer(&persist[0])))
	if ok != 0 {
		result.MaxPersist = persist[genericCredentialType]
	} else if errno, valid := callErr.(windows.Errno); valid {
		result.PersistError = uint32(errno)
	}
	return result, nil
}

func hasRestrictedProbeSID(token windows.Token, sid string) (bool, error) {
	var required uint32
	err := windows.GetTokenInformation(token, windows.TokenRestrictedSids, nil, 0, &required)
	if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || required == 0 {
		return false, fmt.Errorf("size restricted groups: %w", err)
	}
	buffer := make([]byte, required)
	if err := windows.GetTokenInformation(token, windows.TokenRestrictedSids, &buffer[0], required, &required); err != nil {
		return false, err
	}
	groups := (*windows.Tokengroups)(unsafe.Pointer(&buffer[0]))
	for _, group := range groups.AllGroups() {
		if group.Sid.String() == sid {
			return true, nil
		}
	}
	return false, nil
}
