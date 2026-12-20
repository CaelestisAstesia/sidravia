// Package release owns local release metadata and publisher trust without network I/O.
package release

import (
	"errors"
	"strings"
)

// Repository is the single upstream identity used by metadata and transport.
const Repository = "CaelestisAstesia/sidravia"

var (
	ErrMetadata    = errors.New("invalid update release metadata")
	ErrUnsupported = errors.New("update target unsupported")
)

type Selection struct {
	OS             string
	Arch           string
	Kind           string
	Channel        string
	CurrentVersion string
}
type Candidate struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	DownloadURL string `json:"downloadUrl"`
	ReleaseURL  string `json:"releaseUrl"`
	Notes       string `json:"notes"`

	// The transport digest alone never authorizes installation.
	CanApply    bool   `json:"canApply"`
	ApplyReason string `json:"applyReason"`
}

type CheckResult struct {
	State     string     `json:"state"`
	Candidate *Candidate `json:"candidate,omitempty"`

	// PublisherVerified describes this discovery only. Apply verifies again.
	PublisherVerified bool `json:"-"`
}

const MSIInstaller = "msi"

func DesktopArchitecture(arch string) bool { return arch == "amd64" || arch == "arm64" }

// PackageSuffix defines the supported distribution names used by discovery and signed metadata.
func PackageSuffix(s Selection) (string, error) {
	if s.Channel != "stable" && s.Channel != "preview" {
		return "", ErrUnsupported
	}
	if !DesktopArchitecture(s.Arch) {
		return "", ErrUnsupported
	}
	switch s.Kind {
	case MSIInstaller:
		if s.OS == "windows" {
			return "setup.msi", nil
		}
	case "gui-portable":
		if s.OS == "windows" {
			return "gui-portable.zip", nil
		}
		if s.OS == "linux" {
			return "gui-portable.tar.xz", nil
		}
	case "core-portable":
		if s.OS == "windows" {
			return "core-portable.zip", nil
		}
		if s.OS == "linux" {
			return "core-portable.tar.xz", nil
		}
	}
	return "", ErrUnsupported
}

// AssetNameValid binds the canonical archive name to its exact release target.
func AssetNameValid(version string, s Selection, name string) bool {
	suffix, err := PackageSuffix(s)
	return err == nil && name == "sidravia-v"+version+"-"+s.OS+"-"+s.Arch+"-"+suffix
}

// AssetSelection resolves the package type from its canonical release filename.
func AssetSelection(version, name string) (Selection, error) {
	prefix := "sidravia-v" + version + "-"
	if !strings.HasPrefix(name, prefix) {
		return Selection{}, ErrMetadata
	}
	osName, target, _ := strings.Cut(strings.TrimPrefix(name, prefix), "-")
	arch, suffix, _ := strings.Cut(target, "-")
	kind, _, _ := strings.Cut(suffix, ".")
	if suffix == "setup.msi" {
		kind = MSIInstaller
	}
	selection := Selection{OS: osName, Arch: arch, Kind: kind, Channel: "preview"}
	if !AssetNameValid(version, selection, name) {
		return Selection{}, ErrMetadata
	}
	return selection, nil
}
