// Package layout resolves product data paths and installation capabilities.
package layout

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Mode names an explicit runtime layout.
type Mode string

const (
	// ModeInstalled uses OS user directories. Authentication configurations and
	// institution profiles live under the OS user config directory, while
	// runtime info and the daemon log live under the OS user cache directory.
	ModeInstalled Mode = "installed"
	// ModePortable is the data layout declared by a portable distribution. All product paths live under the executable
	// directory and never depend on OS user directories.
	ModePortable Mode = "portable"
)

// Layout holds the resolved runtime locations. Every path is absolute and clean
// on success.
type Layout struct {
	Mode                         Mode
	Namespace                    Namespace
	ExecutableDirectory          string
	ConfigurationsPath           string
	InstitutionProfilesDirectory string
	RuntimeInfoPath              string
	DaemonLogPath                string
	ServiceCacheRoot             string // pinned only in a systemd registration
}

// ConfigurationsFileName is the active catalog. Earlier catalogs are retained
// in their original locations, outside the formal release's active layout.
const ConfigurationsFileName = "configurations.json"
const AlphaBackupName = ".configurations.backup-alpha.json"
const PreviousConfigurationsFileName = "configurations-v5.json"
const PreferencesFileName = "preferences.json"
const PreviousPreferencesFileName = "gui-settings.json"

// PreviousCatalog maps a service leaf back to its own SID, never to the
// unscoped catalog belonging to a different installation.
func (l Layout) PreviousCatalog(service bool) string {
	dir := filepath.Dir(l.ConfigurationsPath)
	if service {
		return filepath.Join(filepath.Dir(filepath.Dir(dir)), filepath.Base(dir)+"-"+PreviousConfigurationsFileName)
	}
	return filepath.Join(dir, PreviousConfigurationsFileName)
}

// CredentialHelperRelativePath locates the private libsecret companion in Linux packages.
const CredentialHelperRelativePath = "libexec/sidravia-credential-helper"

// Resolve determines the data paths of the current executable.
func Resolve() (Layout, error) {
	return ResolveNamespace(Namespace{})
}

// CurrentInstallation returns the package facts for the current executable.
func CurrentInstallation() (Installation, error) {
	exe, err := os.Executable()
	if err != nil {
		return Installation{}, err
	}
	return Inspect(filepath.Dir(exe))
}

// ResolveNamespace resolves the isolated layout for the supplied namespace. The
// production namespace must produce exactly the same paths as Resolve.
func ResolveNamespace(ns Namespace) (Layout, error) {
	return resolveWithNamespace(defaultResolver(), ns)
}

// osResolver bundles the host calls the resolver depends on, so tests can
// inject deterministic functions without enlarging the public API.
type osResolver struct {
	executable    func() (string, error)
	userConfigDir func() (string, error)
	userCacheDir  func() (string, error)
	inspect       func(string) (Installation, error)
}

func defaultResolver() osResolver {
	return osResolver{
		executable:    os.Executable,
		userConfigDir: platformUserConfigDir,
		userCacheDir:  platformUserCacheDir,
		inspect:       Inspect,
	}
}

func resolve(r osResolver) (Layout, error) {
	return resolveWithNamespace(r, Namespace{})
}

func resolveWithNamespace(r osResolver, ns Namespace) (Layout, error) {
	layout, _, err := resolveInstallation(r, ns)
	return layout, err
}

// ResolveInstallation resolves data paths and facts from the same observation.
func ResolveInstallation() (Layout, Installation, error) {
	return resolveInstallation(defaultResolver(), Namespace{})
}

func resolveInstallation(r osResolver, ns Namespace) (Layout, Installation, error) {
	exe, err := r.executable()
	if err != nil {
		return Layout{}, Installation{}, fmt.Errorf("productlayout: resolve executable: %w", err)
	}
	exeDir := filepath.Dir(filepath.Clean(exe))
	if !filepath.IsAbs(exeDir) {
		return Layout{}, Installation{}, fmt.Errorf("productlayout: executable directory is not absolute: %q", exeDir)
	}

	installation, err := r.inspect(exeDir)
	if err != nil {
		return Layout{}, Installation{}, err
	}

	paths, err := dataPaths(r, ns, exeDir, installation.DataMode)
	return paths, installation, err
}

func dataPaths(r osResolver, ns Namespace, exeDir string, mode Mode) (Layout, error) {
	layout := Layout{
		Mode:                mode,
		Namespace:           ns,
		ExecutableDirectory: exeDir,
	}
	switch layout.Mode {
	case ModeInstalled:
		configRoot, err := userRoot(r.userConfigDir, "config")
		if err != nil {
			return Layout{}, err
		}
		cacheRoot, err := userRoot(r.userCacheDir, "cache")
		if err != nil {
			return Layout{}, err
		}
		if ns.IsProduction() {
			layout.ConfigurationsPath = filepath.Join(configRoot, ConfigurationsFileName)
			layout.InstitutionProfilesDirectory = filepath.Join(exeDir, "institution-profiles")
			layout.RuntimeInfoPath = filepath.Join(cacheRoot, "runtime.json")
			layout.DaemonLogPath = filepath.Join(cacheRoot, "logs", "sidraviad.log")
			return layout, nil
		}
		root := filepath.Join(configRoot, "namespaces", ns.String())
		layout.ConfigurationsPath = filepath.Join(root, ConfigurationsFileName)
		layout.InstitutionProfilesDirectory = filepath.Join(root, "institution-profiles")
		layout.RuntimeInfoPath = filepath.Join(root, "runtime.json")
		layout.DaemonLogPath = filepath.Join(root, "logs", "sidraviad.log")
	case ModePortable:
		if ns.IsProduction() {
			layout.ConfigurationsPath = filepath.Join(exeDir, "config", ConfigurationsFileName)
			layout.InstitutionProfilesDirectory = filepath.Join(exeDir, "institution-profiles")
			layout.RuntimeInfoPath = filepath.Join(exeDir, "runtime", "runtime.json")
			layout.DaemonLogPath = filepath.Join(exeDir, "logs", "sidraviad.log")
			return layout, nil
		}
		root := filepath.Join(exeDir, "namespaces", ns.String())
		layout.ConfigurationsPath = filepath.Join(root, ConfigurationsFileName)
		layout.InstitutionProfilesDirectory = filepath.Join(root, "institution-profiles")
		layout.RuntimeInfoPath = filepath.Join(root, "runtime.json")
		layout.DaemonLogPath = filepath.Join(root, "logs", "sidraviad.log")
	}
	return layout, nil
}

// userRoot returns the cleaned Sidravia root under one OS user directory. It
// preserves the resolver cause on failure and rejects a non-absolute result so
// every successful path stays absolute.
func userRoot(dirFunc func() (string, error), label string) (string, error) {
	dir, err := dirFunc()
	if err != nil {
		return "", fmt.Errorf("productlayout: resolve %s directory: %w", label, err)
	}
	root := filepath.Clean(filepath.Join(dir, "Sidravia"))
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("productlayout: %s root is not absolute: %q", label, root)
	}
	return root, nil
}

// ResolveTarget resolves the original product directory for a short-lived
// package host running elsewhere. Like ResolveNamespace it is read-only; the
// caller must separately verify directory ownership before operating on files.
func ResolveTarget(directory string, ns Namespace) (Layout, error) {
	layout, _, err := ResolveTargetInstallation(directory, ns)
	return layout, err
}

// ResolveTargetInstallation resolves target paths and facts from one observation.
func ResolveTargetInstallation(directory string, ns Namespace) (Layout, Installation, error) {
	if !filepath.IsAbs(directory) || filepath.Clean(directory) != directory {
		return Layout{}, Installation{}, errors.New("productlayout: target must be an absolute clean directory")
	}
	r := defaultResolver()
	r.executable = func() (string, error) { return filepath.Join(directory, "sidraviactl"), nil }
	return resolveInstallation(r, ns)
}
