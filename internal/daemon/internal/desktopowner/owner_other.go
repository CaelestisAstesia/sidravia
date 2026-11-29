//go:build !windows && !linux

package desktopowner

func Open(int, string) (Watcher, error) { return nil, ErrUnsupported }
