package main

import (
	"sidravia/internal/background/winservice"
	"sidravia/internal/installation/msi"
)

// The embedded MSI action consumes only the exit code. Do not open user logs.
func checkMachinePackage(action, code, executable, version, related string) int {
	// Installer obtains consent for the per-machine transaction. Its
	// immediate read-only action can still run with the invoking
	// administrator's filtered token. No service grant is made here.
	sid, err := winservice.EligibleOperatorSID()
	if err != nil {
		return 41 // invoking account
	}
	product := msi.Product{Code: code, Version: version}
	stage := 42 // product, feature, service ownership or registration
	if err := msi.CheckMachinePackage(action, product, executable, related, func() error {
		stage = 43 // the invoking administrator must match any registered operator
		_, err := winservice.CheckOperatorRegistration(sid)
		return err
	}); err != nil {
		return stage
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
