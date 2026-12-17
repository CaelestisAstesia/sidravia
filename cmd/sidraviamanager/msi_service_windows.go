package main

import (
	"sidravia/internal/background/winservice"
	"sidravia/internal/installation/msi"
)

// The embedded MSI action consumes only the exit code. Do not open user logs.
func checkMachinePackage(action, code, executable, version, related string) int {
	product := msi.Product{Code: code, Version: version}
	if err := msi.CheckMachinePackage(action, product, executable, related, winservice.CheckUpgradeOperator); err != nil {
		return 1
	}
	return 0
}

func checkMSIService(action, product, executable string) int {
	var err error
	switch action {
	case "check-trial-install", "check-trial-remove", "check-trial-replace":
		err = msi.CheckUpgradeTrial(product, executable, action, func() error {
			sid, err := winservice.ElevatedOperatorSID()
			if err != nil {
				return err
			}
			_, err = winservice.CheckOperatorRegistration(sid)
			return err
		})
	default:
		return 2
	}
	if err != nil {
		return 1
	}
	return 0
}
