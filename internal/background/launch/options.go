// Package launch owns the small, validated contract passed from a
// local client to its sidraviad child through the environment.
package launch

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"sidravia/internal/installation/change"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/contract"
)

// ExitSingletonContention is reserved for an observed existing daemon host.
const ExitSingletonContention = 2

const (
	EnvSessionMode           = "SIDRAVIA_SESSION_MODE"
	EnvMode                  = "SIDRAVIA_DAEMON_MODE"
	EnvDesktopOwnerStart     = "SIDRAVIA_DESKTOP_OWNER_START"
	EnvDesktopOwnerPID       = "SIDRAVIA_DESKTOP_OWNER_PID"
	EnvManagedLog            = "SIDRAVIA_MANAGED_LOG"
	EnvLogLevel              = "SIDRAVIA_LOG_LEVEL"
	EnvSkipAutoLogin         = "SIDRAVIA_SKIP_AUTO_LOGIN"
	EnvNamespace             = "SIDRAVIA_NAMESPACE"
	EnvMSIRecoveryOperation  = "SIDRAVIA_MSI_RECOVERY_OPERATION"
	EnvRecoveryOperation     = "SIDRAVIA_UPDATE_OPERATION"
	EnvRecoveryToken         = "SIDRAVIA_UPDATE_TOKEN"
	EnvRecoveryConfiguration = "SIDRAVIA_UPDATE_CONFIGURATION"
)

// EnvSystemdPackage pins the data layout selected when registering a user unit.
const EnvSystemdPackage = "SIDRAVIA_SYSTEMD_PACKAGE"

type Mode string

const (
	ModeHeadless Mode = "headless"
	ModeDesktop  Mode = "desktop"
	ModeSystemd  Mode = "systemd"
)

var ErrInvalidOptions = errors.New("invalid daemon launch options")

// Options is immutable launch input. DesktopOwnerPID is present only for a
// desktop daemon and is deliberately not a command-line argument.
type Options struct {
	SessionMode          contract.SessionMode
	Mode                 Mode
	DesktopOwnerPID      int
	DesktopOwnerStart    string
	Namespace            string
	SkipAutoLogin        bool
	MSIRecoveryOperation string
	SwitchOperation      string
	SwitchConfiguration  string
	LogLevel             string
	windowsService       bool
}

func Headless() Options { return Options{Mode: ModeHeadless} }

// WindowsService is constructed by the SCM host, outside the child environment.
// This probe runs without unattended authentication until service activation
// and credential storage are available.
func WindowsService() Options {
	return Options{Mode: ModeHeadless, SkipAutoLogin: true, windowsService: true}
}

func (o Options) OwnedByWindowsService() bool { return o.windowsService }

func Desktop(ownerPID int) (Options, error) {
	return New(ModeDesktop, ownerPID, "")
}

func New(mode Mode, ownerPID int, namespace string) (Options, error) {
	if mode == "" {
		mode = ModeHeadless
	}
	ns, err := productlayout.NewNamespace(namespace)
	if err != nil {
		return Options{}, ErrInvalidOptions
	}
	switch mode {
	case ModeHeadless:
		if ownerPID != 0 {
			return Options{}, ErrInvalidOptions
		}
	case ModeSystemd:
		if ownerPID != 0 || !ns.IsProduction() || runtime.GOOS != "linux" {
			return Options{}, ErrInvalidOptions
		}
	case ModeDesktop:
		if ownerPID <= 0 {
			return Options{}, ErrInvalidOptions
		}
	default:
		return Options{}, ErrInvalidOptions
	}
	return Options{Mode: mode, DesktopOwnerPID: ownerPID, Namespace: ns.String()}, nil
}

func (o Options) Validate() error {
	if o.OwnedByWindowsService() &&
		(o.Mode != ModeHeadless || !o.SkipAutoLogin || o.Namespace != "" ||
			o.MSIRecoveryOperation != "" || o.SessionMode != "" ||
			o.SwitchOperation != "" || o.SwitchConfiguration != "") {
		return ErrInvalidOptions
	}
	if o.MSIRecoveryOperation != "" && (runtime.GOOS != "windows" || !o.SkipAutoLogin ||
		!change.ValidID(o.MSIRecoveryOperation) || o.Mode == ModeSystemd) {
		return ErrInvalidOptions
	}
	if o.SessionMode != "" && (o.Mode != ModeHeadless || o.SessionMode != contract.SessionMulti) {
		return ErrInvalidOptions
	}
	if o.DesktopOwnerStart != "" {
		n, err := strconv.ParseUint(o.DesktopOwnerStart, 10, 64)
		if o.Mode != ModeDesktop || err != nil || n == 0 || strconv.FormatUint(n, 10) != o.DesktopOwnerStart {
			return ErrInvalidOptions
		}
	}
	_, err := New(o.Mode, o.DesktopOwnerPID, o.Namespace)
	return err
}

func Parse(modeValue, ownerPIDValue, namespaceValue string) (Options, error) {
	mode := Mode(strings.TrimSpace(modeValue))
	ownerPID := 0
	if ownerPIDValue != "" {
		parsed, err := strconv.Atoi(ownerPIDValue)
		if err != nil {
			return Options{}, ErrInvalidOptions
		}
		ownerPID = parsed
	}
	return New(mode, ownerPID, namespaceValue)
}

// ChildEnvironment returns a new exact child environment. It removes all
// case-insensitive copies of the launch and log keys without mutating parent.
func ChildEnvironment(parent []string, options Options, logLevel string) ([]string, error) {
	if options.OwnedByWindowsService() {
		return nil, ErrInvalidOptions
	}
	if err := options.Validate(); err != nil {
		return nil, err
	}
	if logLevel == "" {
		logLevel = "debug"
	}
	result := make([]string, 0, len(parent)+4)
	for _, entry := range parent {
		name, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(name, EnvSessionMode) || strings.EqualFold(name, EnvDesktopOwnerStart) || strings.EqualFold(name, EnvManagedLog) || strings.EqualFold(name, EnvMode) || strings.EqualFold(name, EnvDesktopOwnerPID) || strings.EqualFold(name, EnvLogLevel) || strings.EqualFold(name, EnvNamespace) || strings.EqualFold(name, EnvSkipAutoLogin) || strings.EqualFold(name, EnvMSIRecoveryOperation) || strings.EqualFold(name, EnvRecoveryOperation) || strings.EqualFold(name, EnvRecoveryToken) || strings.EqualFold(name, EnvRecoveryConfiguration) {
			continue
		}
		result = append(result, entry)
	}
	result = append(result, EnvMode+"="+string(options.Mode), EnvLogLevel+"="+logLevel, EnvManagedLog+"=1")
	if options.SessionMode != "" {
		result = append(result, EnvSessionMode+"="+string(options.SessionMode))
	}
	if options.SkipAutoLogin {
		result = append(result, EnvSkipAutoLogin+"=1")
	}
	if options.MSIRecoveryOperation != "" {
		result = append(result, EnvMSIRecoveryOperation+"="+options.MSIRecoveryOperation)
	}
	if options.Namespace != "" {
		result = append(result, EnvNamespace+"="+options.Namespace)
	}
	if options.Mode == ModeDesktop {
		result = append(result, fmt.Sprintf("%s=%d", EnvDesktopOwnerPID, options.DesktopOwnerPID))
		if options.DesktopOwnerStart != "" {
			result = append(result, EnvDesktopOwnerStart+"="+options.DesktopOwnerStart)
		}
	}
	return result, nil
}
