package msi

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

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

// CheckUpgradeTrial never transfers operator authorization. Any service
// registration key, including an incomplete one, excludes this isolated test.
func CheckUpgradeTrial(code, executable string, removing bool) error {
	owner, err := trialOwner(code, removing)
	if err != nil {
		return err
	}
	if err := checkMachineService(owner, executable, owner.Code != "", true); err != nil {
		return err
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Sidravia\Service`, registry.READ|registry.WOW64_64KEY)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.Join(errors.New("service upgrade trial requires an unprovisioned machine"), key.Close())
}
