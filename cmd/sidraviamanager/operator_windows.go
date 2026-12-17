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
	registered, err := winservice.CheckOperatorRegistration(sid)
	if code := operatorRegistrationCode(action, registered, err); code != "" {
		return operatorTarget{}, code
	}
	target := operatorTarget{Action: action, SID: sid, Product: product.Code, Version: product.Version, Executable: exe}
	// A damaged auxiliary MSI marker must not prevent an existing
	// operator from revoking its own grant on the verified installation.
	if action == "grant" {
		target.installation, err = msi.MachineGenerationSnapshot(product.Code)
		if err != nil {
			return operatorTarget{}, "machine_installation_unverified"
		}
	}
	return target, ""
}

func operatorRegistrationCode(action string, registered bool, err error) string {
	switch {
	case errors.Is(err, winservice.ErrOperatorRecoveryRequired):
		return "operator_recovery_required"
	case errors.Is(err, winservice.ErrOperatorMismatch):
		return "operator_account_mismatch"
	case err != nil:
		return "operator_registration_unverified"
	case action == "grant" && registered:
		return "operator_already_registered"
	case action == "revoke" && !registered:
		return "operator_not_registered"
	case action != "grant" && action != "revoke":
		return "invalid_arguments"
	default:
		return ""
	}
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
