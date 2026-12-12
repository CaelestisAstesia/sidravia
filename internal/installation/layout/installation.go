package layout

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

const (
	DescriptionName         = "sidravia.layout"
	PortableCoreDescription = "sidravia-layout-v1 portable core\n"
	PortableGUIDescription  = "sidravia-layout-v1 portable gui\n"
	InstalledDescription    = "sidravia-layout-v1 installed\n"
	DevelopmentDescription  = "sidravia-layout-v1 development\n"
	descriptionLimit        = 256
)

// releaseBuild is set by the distribution producer for every runtime binary.
var releaseBuild = "no"

// Installation describes the current evidence independently of the data paths
// stored in a service registration or switch journal.
type Installation struct {
	DataMode     Mode   `json:"dataMode"`
	Package      string `json:"package"`
	Profile      string `json:"profile,omitempty"`
	UpdateMethod string `json:"updateMethod"`
	CommandOwner string `json:"commandOwner"`
}

// IsPerUserMSI reports whether the verified installation supports the
// existing user-owned MSI operations.
func (i Installation) IsPerUserMSI() bool {
	return i.DataMode == ModeInstalled && i.Package == "msi" && i.UpdateMethod == "application" && i.CommandOwner == "user"
}

type installationError struct {
	code  string
	cause error
}

func (e *installationError) Error() string { return "productlayout: " + e.code }
func (e *installationError) Unwrap() error { return e.cause }

// ErrorCode reports a stable layout diagnostic without paths or OS errors.
func ErrorCode(err error) string {
	if code := Diagnostic(err); code != "" {
		return code
	}
	return "layout_read_failed"
}

// Diagnostic reports the stable code for layout errors, including wrapped ones.
func Diagnostic(err error) string {
	var failure *installationError
	if errors.As(err, &failure) {
		return failure.code
	}
	return ""
}

// RunningInSidraviaFlatpak reports the sandbox identity of the current executable.
func RunningInSidraviaFlatpak() bool {
	exe, err := os.Executable()
	return err == nil && IsSidraviaFlatpak(filepath.Dir(exe))
}

// Inspect validates the declaration and checks platform evidence for the
// supplied application root. It performs no package-manager or filesystem writes.
func Inspect(directory string) (Installation, error) {
	if !filepath.IsAbs(directory) || filepath.Clean(directory) != directory {
		return Installation{}, &installationError{"layout_invalid", nil}
	}
	legacy, err := present(filepath.Join(directory, "sidravia.portable"))
	if err != nil {
		return Installation{}, err
	}
	description, found, err := readMetadata(filepath.Join(directory, DescriptionName), descriptionLimit)
	if err != nil {
		return Installation{}, err
	}
	if legacy {
		if found {
			return Installation{}, &installationError{"layout_conflict", nil}
		}
		return Installation{}, &installationError{"layout_legacy_portable", nil}
	}
	if !found {
		if releaseBuild == "no" && os.Getenv("SIDRAVIA_DEVELOPMENT") == "1" {
			description = DevelopmentDescription
		} else {
			return Installation{}, &installationError{"layout_missing", nil}
		}
	}
	switch description {
	case PortableCoreDescription, PortableGUIDescription, InstalledDescription, DevelopmentDescription:
	default:
		return Installation{}, &installationError{"layout_invalid", nil}
	}

	manager, core, err := systemPackage(directory)
	if err != nil {
		return Installation{}, err
	}
	if manager != "" {
		if description != InstalledDescription {
			return Installation{}, &installationError{"layout_conflict", nil}
		}
		profile := "gui"
		if core {
			profile = "core"
		}
		if err := checkRunner(directory, profile); err != nil {
			return Installation{}, err
		}
		return Installation{ModeInstalled, manager, profile, "system", "system"}, nil
	}
	if IsSidraviaFlatpak(directory) {
		if description != InstalledDescription {
			return Installation{}, &installationError{"layout_conflict", nil}
		}
		if err := checkRunner(directory, "gui"); err != nil {
			return Installation{}, err
		}
		return Installation{ModeInstalled, "flatpak", "gui", "unavailable", "unavailable"}, nil
	}
	if description == InstalledDescription {
		installed, err := msiInstallation(directory)
		if err != nil {
			return Installation{}, err
		}
		if installed.Profile != "" {
			if err := checkRunner(directory, installed.Profile); err != nil {
				return Installation{}, &installationError{"msi_runner_conflict", err}
			}
			return installed, nil
		}
	}
	switch description {
	case PortableCoreDescription, PortableGUIDescription:
		profile := "core"
		if description == PortableGUIDescription {
			profile = "gui"
		}
		if err := checkRunner(directory, profile); err != nil {
			return Installation{}, err
		}
		return Installation{ModePortable, "portable", profile, "manual", "user"}, nil
	case DevelopmentDescription:
		if releaseBuild != "no" {
			return Installation{}, &installationError{"layout_conflict", nil}
		}
		return Installation{ModeInstalled, "development", "", "unavailable", "user"}, nil
	default:
		return Installation{}, &installationError{"layout_conflict", nil}
	}
}

func checkRunner(directory, profile string) error {
	name := "sidravia_gui"
	if runtime.GOOS == "windows" {
		name = "Sidravia.exe"
	}
	regular, err := statRunner(filepath.Join(directory, name))
	if err != nil {
		return err
	}
	if regular == (profile == "gui") {
		return nil
	}
	return &installationError{"layout_conflict", nil}
}

func statRunner(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, &installationError{"layout_read_failed", err}
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0) {
		return false, &installationError{"layout_conflict", nil}
	}
	return true, nil
}

func present(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, &installationError{"layout_read_failed", err}
	}
	return true, nil
}

// readMetadata opens a bounded ordinary file and checks the opened identity.
func readMetadata(path string, limit int64) (string, bool, error) {
	before, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, &installationError{"layout_read_failed", err}
	}
	if !before.Mode().IsRegular() || before.Size() > limit {
		return "", true, &installationError{"layout_invalid", nil}
	}
	file, err := openMetadata(path)
	if err != nil {
		return "", true, &installationError{"layout_read_failed", err}
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return "", true, &installationError{"layout_read_failed", err}
	}
	if !opened.Mode().IsRegular() || !os.SameFile(before, opened) || opened.Size() > limit {
		return "", true, &installationError{"layout_invalid", nil}
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return "", true, &installationError{"layout_read_failed", err}
	}
	if int64(len(data)) > limit {
		return "", true, &installationError{"layout_invalid", fmt.Errorf("metadata exceeds %d bytes", limit)}
	}
	return string(data), true, nil
}
