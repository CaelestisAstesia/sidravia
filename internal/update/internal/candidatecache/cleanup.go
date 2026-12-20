package candidatecache

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"sidravia/internal/document/securefile"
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
