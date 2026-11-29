package layout

import (
	"os"

	"golang.org/x/sys/unix"
)

func openMetadata(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}
