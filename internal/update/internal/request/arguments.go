package request

import (
	"flag"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/release"
)

type Options struct {
	Channel, Kind, CandidateID string
	Confirmed                  bool
}

func Parse(args []string, version string) (Options, string) {
	flags := flag.NewFlagSet("updater", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	defaultChannel := "stable"
	if v, e := release.ParseVersion(version); e == nil && v.Prerelease() {
		defaultChannel = "preview"
	}
	channel := flags.String("channel", defaultChannel, "")
	kind := flags.String("package", "", "")
	candidateID := flags.String("candidate", "", "")
	confirmed := flags.Bool("confirm", false, "")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return Options{}, "更新参数无效。"
	}
	if *channel != "stable" && *channel != "preview" {
		return Options{}, "更新通道无效。"
	}

	return Options{Channel: *channel, Kind: *kind, CandidateID: *candidateID, Confirmed: *confirmed}, ""
}

// Resolve selects the package type for the calling installation.
func Resolve(kind string, check bool) (productlayout.Layout, string, bool, *Failure) {
	layout, facts, err := productlayout.ResolveInstallation()
	if err != nil {
		return layout, "", false, &Failure{productlayout.ErrorCode(err), "无法确认当前程序布局。请检查安装是否完整。", nil}
	}
	manager, core := facts.Package, facts.Profile == "core"
	wanted := ""
	switch facts.UpdateMethod {
	case "system":
		if !check {
			return layout, "", true, &Failure{"system_package_managed", "此安装由 " + strings.ToUpper(manager) + " 管理，请使用系统包管理器更新。", nil}
		}
		wanted = facts.Profile + "-" + manager
		if kind != "" {
			return layout, "", true, &Failure{"invalid_arguments", strings.ToUpper(manager) + " 的更新包类型由当前安装确定。", nil}
		}
	case "manual":
		if !check {
			return layout, "", false, PortableDownloadOnly()
		}
		wanted = facts.Profile + "-portable"
	case "application":
		switch {
		case facts.Package == "msi":
			wanted = release.MSIInstaller
		case core:
			wanted = release.QtCoreRepository
		default:
			wanted = release.QtGUIRepository
		}
	default:
		return layout, "", false, &Failure{"apply_unavailable", "当前布局没有适用的发行更新。", nil}
	}
	if kind != "" && kind != wanted {
		return layout, "", false, &Failure{"invalid_arguments", "更新包必须与当前安装的组件组合一致。", nil}
	}
	return layout, wanted, facts.UpdateMethod == "system", nil
}

func PortableDownloadOnly() *Failure {
	return &Failure{"portable_download_only", "便携版请从发行页下载新版，并解包到新目录。", nil}
}

func ApplyPlatformSupported() bool {
	return release.DesktopArchitecture(runtime.GOARCH) && runtime.GOOS == "windows"
}

// QtMaintenanceDigest binds the maintenance image to the package toolchain.
var QtMaintenanceDigest string

func ValidApplyTarget(layout productlayout.Layout, kind string) bool {
	if runtime.GOOS != "windows" || layout.Mode != productlayout.ModeInstalled {
		return false
	}
	facts, err := productlayout.Inspect(layout.ExecutableDirectory)
	if err != nil {
		return false
	}
	switch facts.Package {
	case "msi":
		if kind != release.MSIInstaller {
			return false
		}
	case "qt":
		if len(QtMaintenanceDigest) != 64 || release.QtRepositoryProfile(kind) != facts.Profile {
			return false
		}
	default:
		return false
	}
	updater, err := os.Lstat(filepath.Join(layout.ExecutableDirectory, "sidraviaupdater.exe"))
	return err == nil && updater.Mode().IsRegular()
}
