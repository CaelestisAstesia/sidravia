package candidatecache

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"sidravia/internal/document/securefile"
	"sidravia/internal/release"
)

const stateFileName = "state.json"

// Purge removes a cache's recorded downloads before removing their receipt.
func Purge(ctx context.Context, base string, roots []string) error {
	if len(roots) == 0 {
		return nil
	}
	secure, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return err
	}
	release, err := lockCache(filepath.Join(base, "github-operation.lock"))
	if err != nil {
		return err
	}
	defer release()
	for _, root := range roots {
		if err := purgeOne(ctx, &Store{root: root, base: base, secure: secure}); err != nil {
			return err
		}
	}
	return nil
}

func purgeOne(ctx context.Context, cache *Store) error {
	state, exists, failure := cache.Read(ctx)
	if failure != nil {
		return errors.New(failure.Code)
	}
	if !exists {
		return nil
	}
	return purgeState(cache, state)
}

func purgeState(cache *Store, state State) error {
	if state.Retired != nil {
		if state.Retired.Path == state.Downloaded {
			return errors.New("ambiguous cached package")
		}
		if err := removeCached(cache.root, state.Retired.Path, state.Retired.Candidate); err != nil {
			return err
		}
	}
	if state.Downloaded != "" {
		if err := removeCached(cache.root, state.Downloaded, state.Check.Candidate); err != nil {
			return err
		}
	}
	dir, err := os.OpenRoot(cache.root)
	if err != nil {
		return err
	}
	if err := dir.Remove(stateFileName); err != nil {
		return errors.Join(err, dir.Close())
	}
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err := errors.Join(err, dir.Close()); err != nil {
		return err
	}
	if len(entries) == 0 {
		return os.Remove(cache.root)
	}
	return nil
}

// retireDownload runs under the old cache lock. The receipt authorizes
// deletion only, never selection or installation.
func retireDownload(ctx context.Context, store *securefile.SecureStore, base, directory, root string) error {
	if _, err := os.Lstat(filepath.Join(root, stateFileName)); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := securefile.EnsurePlainDirectory(root); err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "msi-apply-") {
			// A detached worker may still need the download. Its transaction
			// owner removes this workspace after the outcome is known.
			return errors.New("MSI workspace present")
		}
	}
	cache := &Store{root: root, base: base, secure: store}
	state, ok, failure := cache.Read(ctx)
	if failure != nil {
		return errors.New(failure.Code)
	}
	if !ok {
		return nil
	}
	s := state.Selection
	if state.CheckedAt.IsZero() || RetiredDirectory(base, directory, s) != root {
		return release.ErrMetadata
	}
	valid := func(c *release.Candidate) bool {
		return c != nil && release.AssetNameValid(c.Version, s, retiredName(c.Name)) && release.ValidateCandidate(*c) == nil
	}
	if state.Downloaded != "" && !valid(state.Check.Candidate) || state.Retired != nil && !valid(state.Retired.Candidate) {
		return release.ErrMetadata
	}
	return purgeState(cache, state)
}
