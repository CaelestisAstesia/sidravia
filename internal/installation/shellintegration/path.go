// Package shellintegration owns short-lived operating-system integration operations.
package shellintegration

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"sidravia/internal/installation/layout"
	"sidravia/internal/installation/userservice"
)

// Result is the versioned, safe machine-readable manager response.
type Result struct {
	Installation             *layout.Installation      `json:"installation,omitempty"`
	Version                  int                       `json:"version"`
	OK                       bool                      `json:"ok"`
	Code                     string                    `json:"code"`
	Capabilities             []string                  `json:"capabilities"`
	Directory                string                    `json:"directory,omitempty"`
	PathEnabled              bool                      `json:"pathEnabled"`
	Changed                  bool                      `json:"changed"`
	Warning                  string                    `json:"warning,omitempty"`
	PathRemovalToken         string                    `json:"pathRemovalToken,omitempty"`
	Autostart                string                    `json:"autostart,omitempty"`
	ManagementMode           string                    `json:"managementMode,omitempty"`
	PathNotice               string                    `json:"pathNotice,omitempty"`
	DaemonAutostartSupported bool                      `json:"daemonAutostartSupported,omitempty"`
	AutostartNeedsRepair     bool                      `json:"autostartNeedsRepair,omitempty"`
	UserService              *userservice.ServiceState `json:"userService,omitempty"`
	GUIAvailable             bool                      `json:"guiAvailable"`
}

// Operation selects the only integration capability currently implemented.
type Operation string

const (
	Status                Operation = "status"
	LayoutStatus          Operation = "status --layout"
	EnablePath            Operation = "path enable"
	DisablePath           Operation = "path disable"
	RemoveUnownedPath     Operation = "path remove-unowned"
	StartGUI              Operation = "autostart set gui"
	StartDaemon           Operation = "autostart set daemon"
	DisableAutostart      Operation = "autostart disable"
	ReconcileAutostart    Operation = "autostart reconcile"
	RemoveMSIIntegration  Operation = "msi uninstall-integration"
	RestoreMSIIntegration Operation = "msi rollback-integration"
)

type pathValue struct {
	text   string
	kind   uint32
	exists bool
}

type pathOwnership uint32

const (
	pathUnowned pathOwnership = iota
	pathAppended
	pathCreated
	pathExpandable uint32 = 2 // Windows REG_EXPAND_SZ.
)

var errPathChanged = errors.New("PATH or its ownership changed before edit")

type pathStore interface {
	read() (pathValue, error)
	ownership(string) (pathOwnership, error)
	replace(string, pathValue, pathValue, pathOwnership, pathOwnership) error
	notify() error
}

// Failure retains the operational cause without exposing it through JSON.
type Failure struct {
	Code  string
	Cause error
}

func (f *Failure) Error() string { return fmt.Sprintf("%s: %v", f.Code, f.Cause) }
func (f *Failure) Unwrap() error { return f.Cause }

// Code returns a stable public failure classification.
func Code(err error) string {
	var failure *Failure
	if errors.As(err, &failure) {
		return failure.Code
	}
	return "integration_failed"
}

func matches(entry, directory string) bool {
	return strings.EqualFold(strings.TrimRight(entry, "\\/"), strings.TrimRight(directory, "\\/"))
}
func contains(value, directory string) bool {
	for _, entry := range strings.Split(value, ";") {
		if entry != "" && matches(entry, directory) {
			return true
		}
	}
	return false
}
func edit(value, directory string, enabled bool) string {
	if enabled {
		if contains(value, directory) {
			return value
		}
		if value == "" {
			return directory
		}
		// Keep any existing empty tail entries so disabling this directory can
		// remove just its segment, even after other PATH entries have changed.
		end := len(strings.TrimRight(value, ";"))
		return value[:end] + ";" + directory + value[end:]
	}
	entries := strings.Split(value, ";")
	for index, entry := range entries {
		if entry == directory {
			return strings.Join(append(entries[:index], entries[index+1:]...), ";")
		}
	}
	return value
}

func withoutOwnedPath(before pathValue, directory string, owned pathOwnership) pathValue {
	if owned == pathCreated && before.text == directory && before.kind == pathExpandable {
		return pathValue{}
	}
	before.text = edit(before.text, directory, false)
	return before
}

// unownedPathToken identifies one exact entry and the PATH value the user saw.
func unownedPathToken(value pathValue, directory string) string {
	if !value.exists {
		return ""
	}
	found := false
	for _, entry := range strings.Split(value.text, ";") {
		if !matches(entry, directory) {
			continue
		}
		if found || entry != directory {
			return ""
		}
		found = true
	}
	if !found {
		return ""
	}
	snapshot := fmt.Sprintf("%d\x00%s\x00%s", value.kind, directory, value.text)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(snapshot)))
}

func operate(store pathStore, directory string, operation Operation, confirmation string) (Result, error) {
	r := Result{Version: 1, Capabilities: []string{"user_path"}, Directory: directory}
	fail := func(code string, err error) (Result, error) {
		r.Code = code
		return r, &Failure{Code: code, Cause: err}
	}
	if operation != Status && operation != EnablePath && operation != DisablePath && operation != RemoveUnownedPath {
		return fail("invalid_arguments", errors.New("unknown operation"))
	}
	if directory == "" || strings.ContainsAny(directory, ";\x00\r\n") {
		return fail("invalid_directory", errors.New("unrepresentable PATH directory"))
	}
	before, err := store.read()
	if err != nil {
		return fail("path_read_failed", err)
	}
	r.PathEnabled = contains(before.text, directory)
	if operation != Status {
		owned, err := store.ownership(directory)
		if err != nil {
			return fail("path_read_failed", err)
		}
		desired := before
		next := owned
		switch {
		case operation == EnablePath && !r.PathEnabled:
			desired.text = edit(before.text, directory, true)
			desired.exists = true
			next = pathAppended
			if !before.exists {
				desired.kind = pathExpandable
				next = pathCreated
			}
		case operation == DisablePath && owned != pathUnowned:
			desired = withoutOwnedPath(before, directory, owned)
			next = pathUnowned
		case operation == DisablePath && r.PathEnabled:
			r.Warning = "path_entry_not_owned"
			r.PathRemovalToken = unownedPathToken(before, directory)
		case operation == RemoveUnownedPath:
			if owned != pathUnowned || confirmation == "" || confirmation != unownedPathToken(before, directory) {
				return fail("path_confirmation_changed", errors.New("unowned PATH entry changed or is ambiguous"))
			}
			desired.text = edit(before.text, directory, false)
		}
		if desired != before || next != owned {
			if err := store.replace(directory, before, desired, owned, next); err != nil {
				if errors.Is(err, errPathChanged) {
					return fail("path_verify_failed", err)
				}
				return fail("path_write_failed", err)
			}
			r.Changed = desired != before
			after, err := store.read()
			if err != nil {
				return fail("path_verify_failed", err)
			}
			r.PathEnabled = contains(after.text, directory)
			if after != desired {
				return fail("path_verify_failed", errors.New("observed PATH differs from write"))
			}
			if r.Changed {
				if err := store.notify(); err != nil {
					r.Warning = "environment_notification_failed"
				}
			}
		}
	}
	r.OK = true
	r.Code = "ok"
	return r, nil
}
