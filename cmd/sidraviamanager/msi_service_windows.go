package main

import "sidravia/internal/installation/msi"

// The embedded MSI action consumes only the exit code. Do not open user logs.
func checkMSIService(product, executable string, removing bool) int {
	if err := msi.CheckMachineService(product, executable, removing); err != nil {
		return 1
	}
	return 0
}
