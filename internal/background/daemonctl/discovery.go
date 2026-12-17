package daemonctl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	launchcontract "sidravia/internal/background/launch"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/contract"
)

// Client is the direct daemon connection consumed by CLI operations.
type Client interface {
	Call(context.Context, string, json.RawMessage) (contract.Response, error)
	Close() error
}

// Identity is the immutable product identity compiled into a local client.
// Runtime information locates a daemon generation; it never supplies the
// client's identity.
type Identity struct {
	ProductVersion string
	BuildID        string
}

var (
	ErrInvalidIdentity        = errors.New("invalid client identity")
	ErrDaemonStopped          = errors.New("daemon is not running")
	ErrConnectionUnavailable  = errors.New("unable to connect to daemon")
	ErrIncompatibleGeneration = errors.New("incompatible daemon generation")
	ErrInstallationMismatch   = errors.New("当前桌面后台来自另一安装目录；请使用该安装的 sidraviactl")
	ErrModeConflict           = errors.New("守护进程正在由另一种模式使用；请先退出当前模式")
	ErrDesktopUnsupported     = errors.New("当前平台不支持图形界面 bootstrap")
)

// NewIdentity validates the identity a client presents to the daemon.
func NewIdentity(productVersion, buildID string) (Identity, error) {
	if strings.TrimSpace(productVersion) == "" || strings.TrimSpace(buildID) == "" {
		return Identity{}, ErrInvalidIdentity
	}
	return Identity{ProductVersion: productVersion, BuildID: buildID}, nil
}

func (identity Identity) validate() error {
	_, err := NewIdentity(identity.ProductVersion, identity.BuildID)
	return err
}

// ProbeState is the read-only state of the generation described by runtime
// information. Probe never changes runtime state or starts a process.
type ProbeState int

const (
	ProbeStopped ProbeState = iota
	ProbeReachable
	ProbeUnreachable
	ProbeMalformed
	ProbeIncompatible
)

type ProbeResult struct {
	Info              contract.RuntimeInfo
	State             ProbeState
	Status            *contract.StatusResult
	leaseBusy         bool
	staleRecord       *contract.RuntimeInfo
	serviceGeneration string
}

// IncompatibleAfterLaunch rejects a competing build. Between lease acquisition
// and publication, the exact abandoned record observed before launch can still
// be on disk. Only that record may be waited out within the startup deadline.
func (r ProbeResult) IncompatibleAfterLaunch(before ProbeResult) bool {
	return r.State == ProbeIncompatible && (before.staleRecord == nil || r.Info != *before.staleRecord)
}

// Probe is read-only and never starts, stops, removes or rewrites runtime state.
func Probe(identity Identity) (ProbeResult, error) { return probeDefault(identity) }

func probe(identity Identity, deps dependencies) (ProbeResult, error) {
	ns, err := deps.namespace()
	if err != nil {
		return ProbeResult{}, wrapSafeOperation("运行命名空间", err)
	}
	return probeWithNamespace(identity, ns, deps)
}

func probeWithNamespace(identity Identity, ns productlayout.Namespace, deps dependencies) (ProbeResult, error) {
	return probeInContext(context.Background(), identity, ns, deps)
}

func probeInContext(ctx context.Context, identity Identity, ns productlayout.Namespace, deps dependencies) (ProbeResult, error) {
	if err := ctx.Err(); err != nil {
		return ProbeResult{}, err
	}
	if err := identity.validate(); err != nil {
		return ProbeResult{}, err
	}
	path, err := deps.runtimeInfoPath(ns)
	if err != nil {
		return ProbeResult{}, wrapSafeOperation("运行信息路径", err)
	}
	info, err := deps.readRuntimeInfo(path)
	if canceled := ctx.Err(); canceled != nil {
		return ProbeResult{}, canceled
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return probeWithoutStatus(ns, path, deps, contract.RuntimeInfo{}, ProbeUnreachable), nil
		}
		return ProbeResult{State: ProbeMalformed}, nil
	}
	if !matchesIdentity(identity, info) {
		// Never dial a different build, even if its record looks valid.
		return probeWithoutStatus(ns, path, deps, info, ProbeIncompatible), nil
	}
	status, statusErr := statusFor(ctx, identity, deps, info)
	if err := ctx.Err(); err != nil {
		return ProbeResult{}, err
	}
	if errors.Is(statusErr, contract.ErrUnsupportedSessionMode) {
		return ProbeResult{Info: info, State: ProbeIncompatible}, nil
	}
	if statusErr != nil || !validApplicationMode(status) {
		if status == nil {
			return probeWithoutStatus(ns, path, deps, info, ProbeUnreachable), nil
		}
		return ProbeResult{Info: info, State: ProbeUnreachable, Status: status}, nil
	}
	return ProbeResult{Info: info, State: ProbeReachable, Status: status}, nil
}

// A record can outlive its writer, including across an upgrade. Only a
// confirmed free lease permits treating such a record as stopped.
func probeWithoutStatus(ns productlayout.Namespace, path string, deps dependencies, info contract.RuntimeInfo, fallback ProbeState) ProbeResult {
	result := ProbeResult{Info: info, State: fallback}
	if deps.singletonBusy == nil {
		if info == (contract.RuntimeInfo{}) {
			return ProbeResult{State: ProbeStopped}
		}
		return result
	}
	busy, err := deps.singletonBusy(ns, path)
	if !busy && err == nil {
		result = ProbeResult{State: ProbeStopped}
		if fallback == ProbeIncompatible {
			result.staleRecord = &info
		}
	} else if fallback == ProbeUnreachable {
		result.leaseBusy = busy
	}
	return result
}

// Connect opens a direct connection to exactly the supplied runtime generation.
func Connect(ctx context.Context, identity Identity, info contract.RuntimeInfo) (Client, error) {
	return connectWithDependencies(ctx, identity, info, defaultDependencies())
}

// ConnectExistingForObservation opens a read-only caller's connection to the
// selected installation's current daemon, including a desktop-owned daemon.
// It never launches a process or changes runtime state.
func ConnectExistingForObservation(ctx context.Context, identity Identity) (Client, error) {
	return connectExisting(ctx, identity, verifyDesktopInstallation)
}

// ConnectExistingForDiagnostics preserves the full diagnostic export's access
// to the current generation selected by the runtime layout.
func ConnectExistingForDiagnostics(ctx context.Context, identity Identity) (Client, error) {
	return connectExisting(ctx, identity, nil)
}

// ConnectExistingForMutation verifies the installation of both desktop and
// headless application daemons without starting a missing generation.
func ConnectExistingForMutation(ctx context.Context, identity Identity) (Client, error) {
	conn, err := connectExistingPolicy(ctx, identity, verifyApplicationInstallation, true)
	return conn.Client, err
}

// GenerationConnection identifies the daemon that accepted this connection.
// The digest is for in-memory equality only and is never sent to the user.
type GenerationConnection struct {
	Client
	Generation [sha256.Size]byte
}

func connectionForGeneration(conn Client, info contract.RuntimeInfo) GenerationConnection {
	return GenerationConnection{Client: conn, Generation: sha256.Sum256([]byte(info.Token))}
}

// ConnectExistingForIssueWatch uses the same installation checks as a mutation
// and supplies a key for comparing snapshots across transport reconnects.
func ConnectExistingForIssueWatch(ctx context.Context, identity Identity) (GenerationConnection, error) {
	return connectExistingPolicy(ctx, identity, verifyApplicationInstallation, true)
}

func connectExisting(ctx context.Context, identity Identity, verifyDesktop func(int) error) (Client, error) {
	conn, err := connectExistingPolicy(ctx, identity, verifyDesktop, false)
	return conn.Client, err
}
func connectExistingPolicy(ctx context.Context, identity Identity, verifyDesktop func(int) error, verifyHeadless bool) (GenerationConnection, error) {
	deps := defaultDependencies()
	ns, err := deps.namespace()
	if err != nil {
		return GenerationConnection{}, err
	}
	if layout, registered, err := serviceLayout(ns); registered || err != nil {
		if err != nil {
			return GenerationConnection{}, err
		}
		return connectServiceGeneration(ctx, identity, layout)
	}
	conn, err := connectExistingApplicationPolicy(ctx, identity, deps, verifyDesktop, verifyHeadless)
	if errors.Is(err, errMachineService) {
		conn, _, err = openMachine(ctx, identity)
	}
	return conn, err
}

func connectExistingApplication(ctx context.Context, identity Identity, deps dependencies, verifyDesktop func(int) error) (Client, error) {
	conn, err := connectExistingApplicationPolicy(ctx, identity, deps, verifyDesktop, false)
	return conn.Client, err
}
func connectExistingApplicationPolicy(ctx context.Context, identity Identity, deps dependencies, verifyDesktop func(int) error, verifyHeadless bool) (GenerationConnection, error) {
	ns, err := deps.namespace()
	if err != nil {
		return GenerationConnection{}, wrapSafeOperation("运行命名空间", err)
	}
	result, err := probeInContext(ctx, identity, ns, deps)
	if err != nil {
		return GenerationConnection{}, err
	}
	switch result.State {
	case ProbeStopped:
		return GenerationConnection{}, ErrDaemonStopped
	case ProbeIncompatible:
		return GenerationConnection{}, ErrIncompatibleGeneration
	case ProbeReachable:
		if result.Status == nil ||
			(result.Status.Mode != string(launchcontract.ModeHeadless) &&
				result.Status.Mode != string(launchcontract.ModeDesktop)) {
			return GenerationConnection{}, ErrModeConflict
		}
		if (verifyHeadless || result.Status.Mode == string(launchcontract.ModeDesktop)) && verifyDesktop != nil {
			if err := verifyDesktop(result.Info.PID); err != nil {
				return GenerationConnection{}, err
			}
		}
	case ProbeUnreachable:
		if result.Status != nil && (result.Status.ProductVersion != identity.ProductVersion || result.Status.BuildID != identity.BuildID) {
			return GenerationConnection{}, ErrIncompatibleGeneration
		}
		return GenerationConnection{}, ErrConnectionUnavailable
	default:
		return GenerationConnection{}, ErrConnectionUnavailable
	}
	connectCtx, cancel := context.WithTimeout(ctx, deps.callTimeout)
	defer cancel()
	connection, err := deps.connect(connectCtx, result.Info, identity)
	if err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return GenerationConnection{}, canceled
		}
		return GenerationConnection{}, ErrConnectionUnavailable
	}
	return connectionForGeneration(connection, result.Info), nil
}

// Application-only platforms retain their existing headless discovery policy.
func verifyApplicationInstallation(pid int) error {
	if !desktopBootstrapSupported() {
		return nil
	}
	return verifyDesktopInstallation(pid)
}

func verifyDesktopInstallation(pid int) error {
	daemonPath, err := desktopDaemonExecutable(pid)
	if err != nil {
		return wrapSafeOperation("核对桌面后台所属安装", err)
	}
	ctlPath, err := os.Executable()
	if err != nil {
		return wrapSafeOperation("核对当前安装", err)
	}
	daemonDir, err := os.Stat(filepath.Dir(daemonPath))
	if err != nil {
		return wrapSafeOperation("核对桌面后台所属安装", err)
	}
	ctlDir, err := os.Stat(filepath.Dir(ctlPath))
	if err != nil {
		return wrapSafeOperation("核对当前安装", err)
	}
	if !os.SameFile(daemonDir, ctlDir) {
		return ErrInstallationMismatch
	}
	return nil
}

func connectWithDependencies(ctx context.Context, identity Identity, info contract.RuntimeInfo, deps dependencies) (Client, error) {
	if err := identity.validate(); err != nil {
		return nil, err
	}
	if !matchesIdentity(identity, info) {
		return nil, ErrIncompatibleGeneration
	}
	return deps.connect(ctx, info, identity)
}

func matchesIdentity(identity Identity, info contract.RuntimeInfo) bool {
	return identity.ProductVersion == info.ProductVersion && identity.BuildID == info.BuildID
}

func statusFor(parent context.Context, identity Identity, deps dependencies, info contract.RuntimeInfo) (*contract.StatusResult, error) {
	ctx, cancel := context.WithTimeout(parent, deps.callTimeout)
	defer cancel()
	conn, err := deps.connect(ctx, info, identity)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	status, err := readDaemonStatus(ctx, conn)
	// Only connection setup can report an unsupported session mode to discovery.
	if errors.Is(err, ErrConnectionUnavailable) {
		return nil, ErrConnectionUnavailable
	}
	if err != nil {
		return nil, err
	}
	return status, checkStatusIdentity(identity, info.PID, status)
}

func readDaemonStatus(ctx context.Context, conn Client) (*contract.StatusResult, error) {
	response, err := conn.Call(ctx, contract.MethodDaemonStatus, json.RawMessage("{}"))
	if err != nil || !response.OK {
		return nil, errors.Join(ErrConnectionUnavailable, err)
	}
	var status contract.StatusResult
	if err := json.Unmarshal(response.Result, &status); err != nil {
		return nil, err
	}
	return &status, nil
}

func checkStatusIdentity(identity Identity, pid int, status *contract.StatusResult) error {
	if status == nil {
		return ErrConnectionUnavailable
	}
	if status.ProductVersion != identity.ProductVersion || status.BuildID != identity.BuildID {
		return ErrIncompatibleGeneration
	}
	if status.PID <= 0 || status.PID != pid {
		return ErrConnectionUnavailable
	}
	return nil
}

func validApplicationMode(status *contract.StatusResult) bool {
	switch status.Mode {
	case string(launchcontract.ModeHeadless), string(launchcontract.ModeSystemd):
		return status.DesktopOwnerPID == nil && status.DesktopOwnerStart == ""
	case string(launchcontract.ModeDesktop):
		return status.DesktopOwnerPID != nil && *status.DesktopOwnerPID > 0
	default:
		return false
	}
}

// ProbeApplication observes the ordinary application-managed layout, including
// during a switch while a distinct systemd registration still exists.
func ProbeApplication(ctx context.Context, identity Identity, ns productlayout.Namespace) (ProbeResult, error) {
	return probeInContext(ctx, identity, ns, defaultDependencies())
}

// ProbeApplicationAt observes the resolved installation rather than the
// current executable, for callers that legitimately run outside the product.
func ProbeApplicationAt(ctx context.Context, identity Identity, target productlayout.Layout) (ProbeResult, error) {
	deps := defaultDependencies()
	deps.runtimeInfoPath = func(productlayout.Namespace) (string, error) { return target.RuntimeInfoPath, nil }
	return probeInContext(ctx, identity, target.Namespace, deps)
}

// ReadRuntimeInfo decodes the generation published at a known registration path.
func ReadRuntimeInfo(path string) (contract.RuntimeInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return contract.RuntimeInfo{}, err
	}
	info, err := contract.DecodeRuntimeInfo(data)
	if err != nil {
		return contract.RuntimeInfo{}, err
	}
	return localRuntimeInfo(path, info)
}

// inspectMachineStatus checks the same connection that proved its generation.
// A service has no application runtime token, endpoint or desktop owner.
func inspectMachineStatus(ctx context.Context, conn Client, identity Identity, pid int) (ProbeResult, error) {
	status, err := readDaemonStatus(ctx, conn)
	if err != nil {
		return ProbeResult{}, err
	}
	if err := checkStatusIdentity(identity, pid, status); err != nil {
		return ProbeResult{}, err
	}
	if status.Mode != contract.DaemonModeWindowsService || status.Status != "running" ||
		status.DesktopOwnerPID != nil || status.DesktopOwnerStart != "" {
		return ProbeResult{}, ErrConnectionUnavailable
	}
	return ProbeResult{State: ProbeReachable, Status: status}, nil
}
