// Command msiintegration runs first-install choices without opening a console.
// MSI resolves the installed manager's file key even for Core-only installs.
package main

import (
	"os"
	"path/filepath"
	"strings"

	"sidravia/internal/installation/shellintegration"
)

func main() {
	if len(os.Args) < 3 || !filepath.IsAbs(os.Args[1]) || !strings.EqualFold(filepath.Base(os.Args[1]), "sidraviamanager.exe") {
		os.Exit(2)
	}
	op := shellintegration.Operation(strings.Join(os.Args[2:], " "))
	switch op {
	case shellintegration.EnablePath, shellintegration.StartGUI, shellintegration.StartDaemon:
		result, err := shellintegration.Run(filepath.Dir(os.Args[1]), op, "")
		if err != nil || !result.OK {
			os.Exit(1)
		}
	default:
		os.Exit(2)
	}
}
