//go:build linux

package shellintegration

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/sys/unix"

	productlayout "sidravia/internal/installation/layout"
)

const (
	StartupDisabled = "disabled"
	StartupGUI      = "gui"
	StartupDaemon   = "daemon"
	StartupConflict = "conflict"
)

type DesktopStartup struct {
	Root      string
	Directory string
	Namespace string
	Package   string
}

type DesktopStartupEntry struct {
	Mode     string
	contents string
}

func NewDesktopStartup(layout productlayout.Layout) (DesktopStartup, error) {
	root, err := productlayout.LinuxUserConfigDir()
	if err != nil || !validAutostartRoot(root) {
		return DesktopStartup{}, errors.Join(errRPMDesktopUnavailable, err)
	}
	manager, _ := productlayout.SystemPackage(layout)
	return DesktopStartup{root, layout.ExecutableDirectory, layout.Namespace.String(), manager}, nil
}

func (s DesktopStartup) entryPath() string {
	name := desktopEntryName
	if s.Namespace != "" {
		name += "-" + base64.RawURLEncoding.EncodeToString([]byte(s.Namespace))
	}
	return filepath.Join(s.Root, "autostart", name+".desktop")
}

func (s DesktopStartup) program(mode string) string {
	if mode == StartupGUI {
		return "sidravia_gui"
	}
	return "sidraviamanager"
}

func (s DesktopStartup) Available(mode string) bool {
	return executableFile(filepath.Join(s.Directory, s.program(mode)))
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

func quoteDesktopArgument(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", "$", `\\$`, "%", "%%").Replace(value) + `"`
}

func (s DesktopStartup) render(mode, icon string, guarded, hidden, legacy bool) string {
	program := s.program(mode)
	if mode == StartupDaemon && legacy {
		program = "sidraviactl"
	}
	header := "[Desktop Entry]\nType=Application\nName=Sidravia\nComment=Sidravia session autostart\nIcon=" +
		strings.ReplaceAll(filepath.Join(s.Directory, icon, "data/icons/sidravia.png"), `\`, `\\`) + "\nTerminal=false\n"
	env := quoteDesktopArgument("SIDRAVIA_NAMESPACE=" + s.Namespace)
	if legacy && mode == StartupGUI {
		return header + "Exec=" + quoteDesktopArgument("/usr/bin/env") + " " + env + " " +
			quoteDesktopArgument(filepath.Join(s.Directory, program)) + " --start-hidden\nX-Sidravia-Owner=linux-gui-v1\n"
	}
	if guarded {
		header += "TryExec=" + strings.ReplaceAll(filepath.Join(s.Directory, program), `\`, `\\`) + "\n"
	}
	args := ""
	switch {
	case mode == StartupDaemon && legacy:
		args = " daemon start --log-level info"
	case mode == StartupDaemon:
		args = " autostart launch --log-level info"
	case hidden:
		args = " --start-hidden"
	}
	return header + "Exec=" + quoteDesktopArgument("/usr/bin/env") + " --chdir " +
		quoteDesktopArgument(s.Directory) + " " + env + " " + quoteDesktopArgument("./"+program) + args +
		"\nX-Sidravia-Owner=linux-desktop-v2\n"
}

func (s DesktopStartup) mode(contents string) string {
	for _, icon := range []string{"", "gui-runtime"} {
		for _, guarded := range []bool{false, s.Package != ""} {
			switch contents {
			case s.render(StartupGUI, icon, guarded, false, false),
				s.render(StartupGUI, icon, guarded, true, false),
				s.render(StartupGUI, icon, guarded, true, true):
				return StartupGUI
			case s.render(StartupDaemon, icon, guarded, false, false),
				s.render(StartupDaemon, icon, guarded, false, true):
				return StartupDaemon
			}
		}
	}
	return StartupConflict
}

func (s DesktopStartup) Read() (DesktopStartupEntry, error) {
	path := s.entryPath()
	err := plainDirectory(filepath.Dir(path))
	if err == nil {
		var data []byte
		data, err = readAutostartFile(path)
		if err == nil {
			return DesktopStartupEntry{s.mode(string(data)), string(data)}, nil
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return DesktopStartupEntry{Mode: StartupDisabled}, nil
	}
	return DesktopStartupEntry{Mode: StartupConflict}, err
}

func (s DesktopStartup) Set(before DesktopStartupEntry, mode string) error {
	if mode == StartupDisabled {
		return s.replace(before, DesktopStartupEntry{Mode: mode})
	}
	if (mode != StartupGUI && mode != StartupDaemon) || !s.Available(mode) ||
		strings.ContainsFunc(s.Directory, unicode.IsControl) {
		return &Failure{Code: "autostart_target_missing", Cause: errRPMDesktopUnavailable}
	}
	icon := ""
	if info, err := os.Stat(filepath.Join(s.Directory, "gui-runtime")); err == nil && info.IsDir() {
		icon = "gui-runtime"
	}
	return s.replace(before, DesktopStartupEntry{mode, s.render(mode, icon, s.Package != "", false, false)})
}

func (s DesktopStartup) Restore(expected, original DesktopStartupEntry) error {
	return s.replace(expected, original)
}

func (s DesktopStartup) replace(before, next DesktopStartupEntry) (resultErr error) {
	if before.Mode == StartupConflict || next.Mode == StartupConflict {
		return errRPMDesktopConflict
	}
	path := s.entryPath()
	parent := filepath.Dir(path)
	if err := ensurePlainDirectory(parent); err != nil {
		return err
	}
	unlock, err := lockAutostartDirectory(parent)
	if err != nil {
		return err
	}
	defer unlock()
	prefix := portableAutostartStage
	if s.Package != "" {
		prefix = packageAutostartStage(s.Package)
	}
	stagePrefix := prefix + filepath.Base(path) + "-"
	entries, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), stagePrefix) && autostartStageName(entry.Name(), prefix) {
			if err := removeAutostartStage(filepath.Join(parent, entry.Name())); err != nil {
				return err
			}
		}
	}
	actual, err := s.Read()
	if err != nil || actual != before {
		return errors.Join(errRPMDesktopConflict, err)
	}
	track := func(enable bool) error {
		if s.Package == "" {
			return nil
		}
		return TrackPackageAutostart(s.Root, enable, s.Package)
	}
	if next.Mode == StartupDisabled {
		if before.Mode != StartupDisabled {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
		return track(false)
	}
	if err := track(true); err != nil {
		return err
	}
	if before == next {
		return nil
	}
	published := false
	defer func() {
		if !published && before.Mode == StartupDisabled {
			resultErr = errors.Join(resultErr, track(false))
		}
	}()
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	stage := filepath.Join(parent, stagePrefix+hex.EncodeToString(nonce[:]))
	if err := os.Mkdir(stage, 0700); err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, removeAutostartStage(stage)) }()
	if err := os.WriteFile(filepath.Join(stage, autostartStageMarker), nil, 0600); err != nil {
		return err
	}
	entry := filepath.Join(stage, "entry")
	file, err := os.OpenFile(entry, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(next.contents)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	actual, err = s.Read()
	if err != nil || actual != before {
		return errors.Join(errRPMDesktopConflict, err)
	}
	if before.Mode == StartupDisabled {
		err = unix.Renameat2(unix.AT_FDCWD, entry, unix.AT_FDCWD, path, unix.RENAME_NOREPLACE)
	} else {
		err = os.Rename(entry, path)
	}
	published = err == nil
	return err
}

func ensurePlainDirectory(dir string) error {
	if !filepath.IsAbs(dir) {
		return errRPMDesktopConflict
	}
	if dir == filepath.Dir(dir) {
		return nil
	}
	if err := ensurePlainDirectory(filepath.Dir(dir)); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errRPMDesktopConflict
	}
	return nil
}
