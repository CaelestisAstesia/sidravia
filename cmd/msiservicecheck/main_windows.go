// Command msiservicecheck is embedded only in the machine MSI. It takes no
// installer properties, opens no user files and cannot change service state.
package main

import (
	"errors"
	"os"

	"sidravia/internal/background/winservice"
)

func main() {
	if len(os.Args) != 1 {
		os.Exit(2)
	}
	if err := winservice.CheckUpgradeIntegrity(); err != nil {
		var failure *winservice.UpgradeFailure
		if errors.As(err, &failure) {
			os.Exit(failure.Stage)
		}
		os.Exit(1)
	}
}
