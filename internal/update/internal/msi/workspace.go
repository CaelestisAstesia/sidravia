package msi

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"sidravia/internal/background/daemonctl"
	"sidravia/internal/document/jsondoc"
	"sidravia/internal/document/securefile"
	"sidravia/internal/release"
	"sidravia/internal/update/internal/candidatecache"
)

// WorkerRequest is the coordinator's operation.json handed to the MSI worker.
type WorkerRequest struct {
	Token, Archive, Installation string
	Updater, Caller              uint32
	Daemon, Desktop              uint32
	Candidate                    release.Candidate
	Manifest, Signature          []byte
	RestartMode, LogLevel        string
	Before                       daemonctl.Identity
}

// Before operations moved to msi/operations the worker lived under the
// download cache. Never derive a deletion path from the request's Archive.
func (prior WorkerRequest) retireWorkspaces(base string) error {
	if matched, err := prior.retireUnder(filepath.Join(base, "msi", "operations"), "operation-"); matched {
		return err
	}
	for _, channel := range []string{"stable", "preview"} {
		root := candidatecache.RetiredDirectory(base, prior.Installation, release.Selection{Kind: release.MSIInstaller, Channel: channel})
		if matched, err := prior.retireUnder(root, "msi-apply-"); matched {
			return err
		}
	}
	return nil
}

// An unreadable, unrelated directory must not veto the next upgrade.
// Only propagate deletion failures after matching the journal, so the
// coordinator can retry with the same receipt.
func (prior WorkerRequest) retireUnder(parent, prefix string) (bool, error) {
	if _, err := os.Lstat(parent); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		deferredInspection()
		return false, nil
	}
	if err := securefile.EnsurePlainDirectory(parent); err != nil {
		deferredInspection()
		return false, nil
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		deferredInspection()
		return false, nil
	}
	for _, entry := range entries {
		suffix, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok || !entry.IsDir() {
			continue
		}
		if _, err := strconv.ParseUint(suffix, 10, 32); err != nil {
			continue
		}
		path := filepath.Join(parent, entry.Name())
		if err := securefile.EnsurePlainDirectory(path); err != nil {
			deferredInspection()
			continue
		}
		dir, err := os.OpenRoot(path)
		if err != nil {
			deferredInspection()
			continue
		}
		owned, err := prior.retireWorker(dir)
		err = errors.Join(err, dir.Close())
		if owned {
			if err != nil {
				return true, err
			}
			return true, os.Remove(path)
		}
		if err != nil {
			deferredInspection()
		}
	}
	return false, nil
}

func deferredInspection() {
	slog.Debug("无法核实旧安装工作目录，已跳过", "event", "msi_workspace_inspection_deferred")
}

func (prior WorkerRequest) retireWorker(dir *os.Root) (bool, error) {
	const spec = "operation.json"
	files, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return false, err
	}
	for _, f := range files {
		switch f.Name() {
		case spec:
			info, err := dir.Lstat(spec)
			if err != nil || !info.Mode().IsRegular() {
				return false, err
			}
		case "sidravia-msi-worker.exe", "worker.log", "installation.log", "cleanup.log":
			continue
		default:
			return false, nil
		}
	}
	f, err := dir.Open(spec)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	const limit = 2 * release.ReleaseManifestLimit
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return false, err
	}
	var op WorkerRequest
	if len(data) > limit || jsondoc.DecodeStrict(data, &op) != nil || op.Token != prior.Token ||
		op.Installation != prior.Installation || !candidatecache.SamePackage(&op.Candidate, &prior.Candidate) ||
		!bytes.Equal(op.Manifest, prior.Manifest) || !bytes.Equal(op.Signature, prior.Signature) {
		return false, nil
	}
	// On Windows even Lstat can fail for an exclusively held log. Only
	// report that failure once the request proves this workspace is ours.
	for _, entry := range files {
		if entry.Name() == spec {
			continue
		}
		info, err := dir.Lstat(entry.Name())
		if err != nil {
			return true, err
		}
		if !info.Mode().IsRegular() {
			return false, nil
		}
	}
	// Remove the executable first (Windows denies deletion while running).
	// Keep the request as the retry key until every other leaf is gone.
	for _, name := range []string{"sidravia-msi-worker.exe", "worker.log", "installation.log", "cleanup.log", spec} {
		if err := dir.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return true, err
		}
	}
	return true, nil
}
