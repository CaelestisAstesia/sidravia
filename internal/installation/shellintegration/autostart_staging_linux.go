//go:build linux

package shellintegration

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	productlayout "sidravia/internal/installation/layout"
)

func packageAutostartStage(manager string) string { return ".sidravia-autostart-" + manager + "-" }

const portableAutostartStage = ".sidravia-autostart-app-"
const autostartStageMarker = ".sidravia-stage"
const previousAutostartStageMarker = ".sidravia-stage-v1"

// The desktop writer reserves a unique path for each publication.
// Its contents can be retired after a crash without reading the
// partially written entry. Any unexpected object is kept intact.
func RecoverAutostartStaging(path string) error {
	layout, err := productlayout.Resolve()
	if err != nil {
		return err
	}
	prefix := portableAutostartStage
	if manager, _ := productlayout.SystemPackage(layout); manager != "" {
		prefix = packageAutostartStage(manager)
	}
	root, err := productlayout.LinuxUserConfigDir()
	if err != nil || !filepath.IsAbs(root) {
		return errors.Join(errRPMDesktopConflict, err)
	}
	parent := filepath.Join(filepath.Clean(root), "autostart")
	if !autostartStageName(filepath.Base(path), prefix) || filepath.Join(parent, filepath.Base(path)) != path {
		return errRPMDesktopConflict
	}
	return removeAutostartStage(path)
}

func autostartStageName(name, prefix string) bool {
	name, ok := strings.CutPrefix(name, prefix)
	desktop, nonce, found := strings.Cut(name, ".desktop-")
	if !ok || !found || len(nonce) != 32 {
		return false
	}
	_, err := hex.DecodeString(nonce)
	_, canonical := desktopEntryNamespace(desktop + ".desktop")
	return err == nil && canonical
}

func removeAutostartStage(path string) error {
	if err := plainDirectory(filepath.Dir(path)); err != nil {
		return err
	}
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if stat.Uid != uint32(os.Geteuid()) || stat.Mode&(unix.S_IFMT|07777) != unix.S_IFDIR|0700 {
		return errRPMDesktopConflict
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	original, err := dir.Stat(".")
	if err != nil {
		return err
	}
	if native, ok := original.Sys().(*syscall.Stat_t); !ok || native.Ino != stat.Ino || native.Dev != stat.Dev {
		return errRPMDesktopConflict
	}
	handle, err := dir.Open(".")
	if err != nil {
		return err
	}
	entries, err := handle.ReadDir(-1)
	if err := errors.Join(err, handle.Close()); err != nil {
		return err
	}
	var staged bool
	var marker string
	// Check every entry before deleting anything. Only a marker created
	// atomically before the payload can identify a partial write as ours.
	for _, entry := range entries {
		if entry.Name() != "entry" && entry.Name() != autostartStageMarker && entry.Name() != previousAutostartStageMarker {
			return errRPMDesktopConflict
		}
		info, err := dir.Lstat(entry.Name())
		if entry.Name() == "entry" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		fileStat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.Mode().IsRegular() || fileStat.Uid != stat.Uid || fileStat.Nlink != 1 {
			return errRPMDesktopConflict
		}
		if entry.Name() != "entry" {
			if info.Size() != 0 || marker != "" {
				return errRPMDesktopConflict
			}
			marker = entry.Name()
		} else {
			staged = true
		}
	}
	if staged {
		if marker == "" {
			return errRPMDesktopConflict
		}
		if err := dir.Remove("entry"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if marker != "" {
		if err := dir.Remove(marker); err != nil {
			return err
		}
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(original, current) {
		return errors.Join(errRPMDesktopConflict, err)
	}
	return os.Remove(path)
}

func cleanupPackageAutostartStages(root, manager string) error {
	parent := filepath.Join(root, "autostart")
	if err := plainDirectory(parent); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	var resultErr error
	for _, entry := range entries {
		if autostartStageName(entry.Name(), packageAutostartStage(manager)) {
			resultErr = errors.Join(resultErr, removeAutostartStage(filepath.Join(parent, entry.Name())))
		}
	}
	return resultErr
}
