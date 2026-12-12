package main

import (
	"errors"

	"sidravia/internal/background/winservice"
	"sidravia/internal/installation/msi"
)

func currentOperatorTarget(action string) (operatorTarget, string) {
	sid, err := winservice.ElevatedOperatorSID()
	if err != nil {
		return operatorTarget{}, "elevated_administrator_required"
	}
	product, exe, err := msi.InstalledServiceTarget()
	if errors.Is(err, msi.ErrMachineServiceActive) {
		return operatorTarget{}, "service_not_stopped"
	}
	if err != nil {
		return operatorTarget{}, "machine_installation_unverified"
	}
	return operatorTarget{Action: action, SID: sid, Product: product.Code, Version: product.Version, Executable: exe}, ""
}

func applyOperator(target operatorTarget) error {
	switch target.Action {
	case "grant":
		return winservice.GrantOperator(target.Product, target.Executable, target.SID)
	case "revoke":
		return winservice.RevokeOperator(target.Product, target.Executable, target.SID)
	default:
		return winservice.ErrAccessDenied
	}
}
