package layout

import (
	"bufio"
	"io"
	"os"
	"strings"
)

const (
	flatpakExecutableDirectory = "/app/lib/sidravia"
	flatpakApplicationID       = "io.github.CaelestisAstesia.Sidravia"
)

// IsSidraviaFlatpak reports whether the exact package directory belongs to
// Sidravia inside a Flatpak sandbox. The root metadata is supplied by Flatpak.
func IsSidraviaFlatpak(directory string) bool {
	if directory != flatpakExecutableDirectory {
		return false
	}
	info, err := os.Open("/.flatpak-info")
	if err != nil {
		return false
	}
	defer info.Close()
	return hasFlatpakApplication(info)
}

func hasFlatpakApplication(reader io.Reader) bool {
	lines := bufio.NewScanner(reader)
	lines.Buffer(make([]byte, 1024), 4096)
	application := false
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if strings.HasPrefix(line, "[") {
			if application {
				break
			}
			application = line == "[Application]"
		}
		key, value, found := strings.Cut(line, "=")
		if application && found && strings.TrimSpace(key) == "name" {
			return strings.TrimSpace(value) == flatpakApplicationID
		}
	}
	return false
}
