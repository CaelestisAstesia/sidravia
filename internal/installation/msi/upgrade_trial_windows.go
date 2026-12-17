package msi

import "errors"

// Only these two isolated x64 products participate. Neither is an ordinary
// machine package. The original product also checks itself on nested removal.
const (
	trialA = "{E624FA0B-CB26-5112-83BD-2279B570F3F2}"
	trialB = "{12074DE4-B8D3-55F5-AD9E-5FF4E2881EA0}"
)

func trialOwner(code string, removing bool) (Product, error) {
	switch code {
	case trialA:
		if !removing {
			return Product{}, nil // A must start on an empty machine.
		}
		return Product{Code: trialA, Version: "0.8.1"}, nil
	case trialB:
		if !removing {
			return Product{Code: trialA, Version: "0.8.1"}, nil
		}
		return Product{Code: trialB, Version: "0.8.2"}, nil
	default:
		return Product{}, errors.New("not a service upgrade trial product")
	}
}

// CheckUpgradeTrial permits an existing grant only during the two halves of
// the isolated replacement. The manager owns operator identity verification.
func CheckUpgradeTrial(code, executable, action string, checkOperator func() error) error {
	owners, replacing, err := trialOwners(code, action)
	if err != nil {
		return err
	}
	if !replacing {
		return checkUnprovisionedMachine(executable, owners...)
	}
	if err := checkMachineService(executable, owners...); err != nil {
		return err
	}
	if checkOperator == nil {
		return ErrMachineRegistrationPresent
	}
	return checkOperator()
}

// A caller-supplied upgrade property alone cannot authorize removal: the
// late nested action must see both exact products as installed owners.
func trialOwners(code, action string) ([]Product, bool, error) {
	owner, err := trialOwner(code, action != "check-trial-install")
	if err != nil {
		return nil, false, err
	}
	switch action {
	case "check-trial-install":
		if code == trialA {
			return nil, false, nil
		}
		return []Product{owner}, true, nil
	case "check-trial-remove":
		return []Product{owner}, false, nil
	case "check-trial-replace":
		if code == trialA {
			successor, err := trialOwner(trialB, true)
			return []Product{owner, successor}, true, err
		}
	}
	return nil, false, ErrMachineOwnerMismatch
}
