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
		code := productlayout.ErrorCode(err)
		message := "无法确认当前程序布局。请检查安装是否完整。"
		switch code {
		case "msi_registration_conflict":
			message = "Windows Installer 登记或组件归属不一致。请在 Windows 的已安装应用中检查 Sidravia。"
		case "msi_feature_conflict":
			message = "Windows Installer 登记的 Core 和桌面组件状态不一致。请检查安装类型。"
		case "msi_runner_conflict":
			message = "桌面程序与 Windows Installer 登记的安装类型不一致。请检查当前安装文件。"
		}
		return layout, "", false, &Failure{code, message, nil}
	}
	wanted, managed, failure := ResolvePackage(facts, kind, check)
	return layout, wanted, managed, failure
}

const SystemPackageManaged = "system_package_managed"

// ResolvePackage uses the verified installation snapshot without probing again.
func ResolvePackage(facts productlayout.Installation, kind string, check bool) (string, bool, *Failure) {
	manager := facts.Package
	wanted := ""
	switch {
	case manager == "msi":
		if !facts.IsPerUserMSI() || (facts.Profile != "gui" && facts.Profile != "core") {
			return "", false, &Failure{"apply_unavailable", "当前 Windows 安装范围暂不支持应用内更新。", nil}
		}
		wanted = release.MSIInstaller
	case facts.UpdateMethod == "system":
		if !check {
			return "", true, &Failure{SystemPackageManaged, "此安装由 " + strings.ToUpper(manager) + " 管理，请使用系统包管理器更新。", nil}
		}
		wanted = facts.Profile + "-" + manager
		if kind != "" {
			return "", true, &Failure{"invalid_arguments", strings.ToUpper(manager) + " 的更新包类型由当前安装确定。", nil}
		}
	case facts.UpdateMethod == "manual":
		if !check {
			return "", false, PortableDownloadOnly()
		}
		wanted = facts.Profile + "-portable"
	default:
		return "", false, &Failure{"apply_unavailable", "当前布局没有适用的发行更新。", nil}
	}
	if kind != "" && kind != wanted {
		return "", false, &Failure{"invalid_arguments", "更新包必须与当前安装的组件组合一致。", nil}
	}
	return wanted, facts.UpdateMethod == "system", nil
}

func PortableDownloadOnly() *Failure {
	return &Failure{"portable_download_only", "便携版请从发行页下载新版，并解包到新目录。", nil}
}

func ApplyPlatformSupported() bool {
	return release.DesktopArchitecture(runtime.GOARCH) && runtime.GOOS == "windows"
}

func ValidApplyTarget(layout productlayout.Layout, kind string) bool {
	if runtime.GOOS != "windows" || layout.Mode != productlayout.ModeInstalled {
		return false
	}
	facts, err := productlayout.Inspect(layout.ExecutableDirectory)
	if err != nil || !facts.IsPerUserMSI() || kind != release.MSIInstaller {
		return false
	}
	updater, err := os.Lstat(filepath.Join(layout.ExecutableDirectory, "sidraviaupdater.exe"))
	return err == nil && updater.Mode().IsRegular()
}
