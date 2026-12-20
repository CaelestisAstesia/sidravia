package candidatecache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sidravia/internal/document/jsondoc"
	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/change"
	"sidravia/internal/installation/layout"
	"sidravia/internal/release"
	packagefiles "sidravia/internal/release/files"
)

// RetirePortable never scans other copies or creates a cache for a new copy.
// Only the pre-candidates layout ever downloaded portable packages.
func RetirePortable(ctx context.Context, directory string) error {
	base, err := layout.UpdateCacheRoot()
	if err != nil {
		return err
	}
	return retirePortable(ctx, base, directory)
}

func retirePortable(ctx context.Context, base, directory string) error {
	var roots []string
	for _, kind := range []string{"core-portable", "gui-portable"} {
		for _, channel := range []string{"stable", "preview"} {
			root := Directories(base, directory, release.Selection{Kind: kind, Channel: channel})[0]
			info, err := os.Lstat(filepath.Join(root, stateFileName))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil || !info.Mode().IsRegular() {
				return release.ErrMetadata
			}
			roots = append(roots, root)
		}
	}
	if len(roots) == 0 {
		return nil
	}
	if err := securefile.EnsurePlainDirectory(base); err != nil {
		return err
	}
	unlock, err := lockCache(filepath.Join(base, "github-operation.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return err
	}

	// Old workers could outlive the downloader. Check their own journal
	// under the same operation lock, and leave all recovery material intact.
	physical, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return err
	}
	if filepath.Separator == '\\' {
		physical = strings.ToLower(physical)
	}
	key := sha256.Sum256([]byte(physical))
	operation := filepath.Join(base, "operations", hex.EncodeToString(key[:]))
	if _, err := os.Lstat(operation); err == nil {
		if err := securefile.EnsurePlainDirectory(operation); err != nil {
			return err
		}
		releaseLock, err := lockCache(filepath.Join(operation, "operation.lock"))
		if err != nil {
			return err
		}
		defer releaseLock()
		data, exists, err := store.Read(ctx, filepath.Join(operation, "current.json"), 512<<10)
		if err != nil {
			return err
		}
		if !exists || !finishedPortable(data, directory) {
			return release.ErrMetadata
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, root := range roots {
		cache := &Store{root: root, base: base, secure: store}
		state, ok, failure := cache.Read(ctx)
		if failure != nil {
			return errors.New(failure.Code)
		}
		if !ok {
			continue
		}
		s := state.Selection
		if state.CheckedAt.IsZero() || Directories(base, directory, s)[0] != root {
			return release.ErrMetadata
		}
		valid := func(c *release.Candidate) bool {
			return c != nil && release.AssetNameValid(c.Version, s, retiredName(c.Name)) && release.ValidateCandidate(*c) == nil
		}
		if state.Downloaded != "" && !valid(state.Check.Candidate) || state.Retired != nil && !valid(state.Retired.Candidate) {
			return release.ErrMetadata
		}
		if err := purgeState(cache, state); err != nil {
			return err
		}
	}
	return nil
}

// Only obsolete download receipts may refer to gzip. The actual path and
// checksum are still checked against the original filename before removal.
func retiredName(name string) string {
	if strings.HasSuffix(name, ".tar.gz") {
		return strings.TrimSuffix(name, ".gz") + ".xz"
	}
	return name
}

func finishedPortable(data []byte, directory string) bool {
	var record struct {
		SchemaVersion      int
		OperationID, Phase string
		Source, Target     change.Target
		Package            struct {
			CandidateID, Name, SHA256 string
			Size                      int64
		}
		Manifest, Signature  []byte
		CreatedAt, UpdatedAt time.Time
		FailureCode          string
		Recovery             json.RawMessage
	}
	if jsondoc.DecodeStrict(data, &record) != nil {
		return false
	}
	// A managed service may still have a rollback tree after a terminal
	// transition. Never try to resume or dismantle that protocol here.
	var recovery struct{ ManagedService bool }
	if record.Recovery != nil && (json.Unmarshal(record.Recovery, &recovery) != nil || recovery.ManagedService) {
		return false
	}
	switch record.Phase {
	case "completed":
		if record.FailureCode != "" {
			return false
		}
	case "aborted":
		if record.FailureCode != "cancelled" && record.FailureCode != "preparation_failed" {
			return false
		}
	default:
		return false
	}
	before, err := release.ParseVersion(record.Source.Version)
	if err != nil {
		return false
	}
	after, err := release.ParseVersion(record.Target.Version)
	if err != nil || after.Compare(before) <= 0 {
		return false
	}
	selection, err := release.AssetSelection(record.Target.Version, retiredName(record.Package.Name))
	if err != nil || (selection.Kind != "core-portable" && selection.Kind != "gui-portable") {
		return false
	}
	return change.ValidID(record.OperationID) && record.SchemaVersion == 1 &&
		!record.CreatedAt.IsZero() && !record.UpdatedAt.Before(record.CreatedAt) &&
		len(record.Manifest) > 0 && len(record.Signature) > 0 && record.Package.Size > 0 &&
		record.Source.ID == directory && record.Target.ID == directory &&
		record.Source.Layout == "portable" && record.Target.Layout == "portable" &&
		record.Source.Validate() == nil && record.Target.Validate() == nil && record.Package.CandidateID != "" && packagefiles.ValidSHA256(record.Package.SHA256)
}
