package main

import "sidravia/internal/installation/msi"

// The embedded MSI action consumes only the exit code. Do not open user logs.
func checkMSIService(action, product, executable string) int {
	var err error
	switch action {
	case "check-service-install", "check-service-remove":
		err = msi.CheckMachineService(product, executable, action == "check-service-remove")
	case "check-trial-install", "check-trial-remove":
		err = msi.CheckUpgradeTrial(product, executable, action == "check-trial-remove")
	default:
		return 2
	}
	if err != nil {
		return 1
	}
	return 0
}
