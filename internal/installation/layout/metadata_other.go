//go:build !linux && !windows

package layout

import "os"

func openMetadata(path string) (*os.File, error) { return os.Open(path) }
