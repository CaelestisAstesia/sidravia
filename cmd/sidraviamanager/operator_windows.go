package main

import (
	"errors"
	"path/filepath"
	"sidravia/internal/installation/shellintegration"

	"sidravia/internal/background/winservice"
	"sidravia/internal/installation/msi"
)

func currentOperatorTarget(action string) (operatorTarget, string) {
	sid, err := winservice.ElevatedOperatorSID()
	if err != nil {
		return operatorTarget{}, "elevated_administrator_required"
	}
	var product msi.Product
	var exe string
	var automatic bool
	if startupAction(action) {
		product, exe, automatic, err = msi.InstalledStartupTarget()
	} else {
		product, exe, err = msi.InstalledServiceTarget()
	}
	if errors.Is(err, msi.ErrMachineServiceActive) {
		return operatorTarget{}, "service_not_stopped"
	}
	if err != nil {
		return operatorTarget{}, "machine_installation_unverified"
	}
	present, err := msi.MachineServiceInstalled()
	var registered bool
	if err == nil && present {
		registered, err = winservice.CheckOperatorRegistration(sid)
	}
	if code := operatorRegistrationCode(action, registered, err); code != "" {
		return operatorTarget{}, code
	}
	// Only preview a transition. If the mode changed during confirmation,
	// resolving the same action again must fail before applying it.
	if startupAction(action) && automatic == (action == "automatic") {
		return operatorTarget{}, "service_startup_unchanged"
	}
	target := operatorTarget{Action: action, SID: sid, Product: product.Code, Version: product.Version, Executable: exe}
	// A damaged auxiliary MSI marker must not prevent an existing
	// operator from revoking its own grant on the verified installation.
	if action != "revoke" {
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
	case !validOperatorAction(action):
		return "invalid_arguments"
	case action != "grant" && !registered:
		return "operator_not_registered"
	default:
		return ""
	}
}

func applyOperator(target operatorTarget) error {
	switch target.Action {
	case "grant":
		return shellintegration.WithLoginStartupDisabled(filepath.Dir(target.Executable), func() error { return winservice.GrantOperator(target.Product, target.Executable, target.SID) })
	case "revoke":
		return winservice.RevokeOperator(target.Product, target.Executable, target.SID)
	case "automatic", "manual":
		return winservice.SetOperatorStartup(target.Product, target.Executable, target.SID, target.Action == "automatic")
	default:
		return winservice.ErrAccessDenied
	}
}
