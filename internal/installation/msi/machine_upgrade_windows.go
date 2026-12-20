package msi

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"runtime"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// Match packaging/windows/msi/build.py product_identity. UUIDv5 names the
// architecture-specific product, not an authentication mechanism. Inventory proves ownership.
func machineProduct(p Product) bool {
	if !p.Valid() {
		return false
	}
	// WiX spells Go's amd64 target x64. Preserve existing product codes.
	var platform string
	switch runtime.GOARCH {
	case "amd64":
		platform = "x64"
	case "arm64":
		platform = "arm64"
	default:
		return false
	}
	family, err := PerMachine.family()
	if err != nil {
		return false
	}
	namespace, err := hex.DecodeString(strings.ReplaceAll(strings.Trim(family.upgradeCode, "{}"), "-", ""))
	if err != nil || len(namespace) != 16 {
		return false
	}
	h := sha1.New()
	if _, err := h.Write(append(namespace, platform+":"+p.Version...)); err != nil {
		return false
	}
	id := h.Sum(nil)
	id[6] = id[6]&0x0f | 0x50
	id[8] = id[8]&0x3f | 0x80
	return p.Code == fmt.Sprintf("{%X-%X-%X-%X-%X}", id[:4], id[4:6], id[6:8], id[8:10], id[10:16])
}

// A property may identify one candidate, never establish it as an owner.
// During late removal both registrations must be visible and agree on
// features. Failure here rolls back the entire replacement.
func machineUpgradePair(action string, product Product, related string, installed map[string]Product) bool {
	if !machineProduct(product) {
		return false
	}
	switch action {
	case "check-service-install":
		if related == "" {
			return len(installed) == 0
		}
		prior, ok := installed[related]
		return ok && len(installed) == 1 && machineProduct(prior) && prior.OlderThan(product)
	case "check-service-remove":
		return related == "" && len(installed) == 1 && installed[product.Code] == product
	case "check-service-replace":
		next, ok := installed[related]
		return ok && len(installed) == 2 && installed[product.Code] == product && machineProduct(next) && product.OlderThan(next)
	default:
		return false
	}
}

// CheckMachinePackage validates an embedded machine MSI action. The manager
// verifies the operator separately, after the exact stopped service is known.
func CheckMachinePackage(action string, product Product, executable, related string, checkOperator func() error) error {
	checkStartup := requireManual
	if related != "" {
		checkStartup = checkReplacementStartup
	}
	err := inspectMachineService(executable, checkStartup, func(installed map[string]Product) error {
		if !machineUpgradePair(action, product, related, installed) {
			return ErrMachineOwnerMismatch
		}
		var desktop, seen bool
		for _, owner := range installed {
			has, err := PerMachine.HasDesktop(owner)
			if err != nil {
				return err
			}
			if seen && desktop != has {
				return ErrMachineOwnerMismatch
			}
			desktop, seen = has, true
		}
		return nil
	})
	if err != nil {
		return err
	}
	present, err := MachineServiceInstalled()
	if err != nil {
		return err
	}
	if action == "check-service-remove" && present {
		return ErrMachineRegistrationPresent
	}
	if !present || related == "" {
		return requireRegistrationAbsent(registry.LOCAL_MACHINE, `SOFTWARE\Sidravia\Service`)
	}
	if checkOperator == nil {
		return ErrMachineRegistrationPresent
	}
	return checkOperator()
}

// The operator and integrity actions verify the registration contents.
// An absent registration is acceptable only for a manual service.
func checkReplacementStartup(automatic bool) error {
	if !automatic {
		return nil
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Sidravia\Service`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	return key.Close()
}
