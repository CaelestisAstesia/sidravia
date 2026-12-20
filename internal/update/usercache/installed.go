// Package usercache manages product-owned release cache entries.
package usercache

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"sidravia/internal/release"
	"sidravia/internal/update/internal/candidatecache"
)

// Installed identifies cache entries keyed to the installed executable root.
// The transport backoff, shared lock and portable selections are separate.
type Installed struct {
	base  string
	roots []string
}

func InspectInstalled(userCacheRoot, executableDirectory string) (Installed, error) {
	result := Installed{base: filepath.Join(userCacheRoot, "updates")}
	// Retired Inno Setup entries remain eligible for user-requested cleanup.
	for _, kind := range []string{release.MSIInstaller, "setup", "core-rpm", "gui-rpm", "core-deb", "gui-deb"} {
		for _, channel := range []string{"stable", "preview"} {
			selection := release.Selection{Kind: kind, Channel: channel}
			for _, root := range []string{
				candidatecache.Directory(result.base, executableDirectory, selection),
				candidatecache.RetiredDirectory(result.base, executableDirectory, selection),
			} {
				info, err := os.Lstat(root)
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
					return Installed{}, errors.New("unavailable installed update cache")
				}
				result.roots = append(result.roots, root)
			}
		}
	}
	return result, nil
}

func (cache Installed) Present() bool { return len(cache.roots) != 0 }

func (cache Installed) Remove(ctx context.Context) error {
	return candidatecache.Purge(ctx, cache.base, cache.roots)
}
