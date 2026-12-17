//go:build windows

package msi

import (
	"encoding/hex"
	"errors"
	"time"

	"golang.org/x/sys/windows/registry"
)

// Windows Installer owns the value named by ProductCode and removes it when
// that product uninstalls. Manual installs start with "manual"; the first
// update records an identifier before it can preserve recovery intent.
const generationKey = `Software\Sidravia\Installer\Products`

// ValidGeneration recognizes the lowercase 128-bit update identifier.
func ValidGeneration(value string) bool {
	data, err := hex.DecodeString(value)
	return err == nil && len(data) == 16 && hex.EncodeToString(data) == value
}

func readGeneration(key registry.Key, productCode string) (string, error) {
	value, kind, err := key.GetStringValue(productCode)
	if err != nil {
		return "", err
	}
	if kind != registry.SZ || (value != "manual" && !ValidGeneration(value)) {
		return "", errors.New("invalid MSI installation generation")
	}
	return value, nil
}

// Generation reads the per-user marker owned by the specified MSI product.
func Generation(productCode string) (string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, generationKey, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	return readGeneration(key, productCode)
}

// EnsureGeneration stamps a manual install while the update holds the installation
// gate. Existing upgrade generations remain unchanged.
func EnsureGeneration(product Product, token string) (string, error) {
	if !ValidGeneration(token) {
		return "", errors.New("invalid MSI transaction token")
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, generationKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	value, err := readGeneration(key, product.Code)
	if err != nil || value != "manual" {
		return value, err
	}
	if err := key.SetStringValue(product.Code, token); err != nil {
		return "", err
	}
	return token, nil
}

// MachineGenerationSnapshot binds a grant preview to the currently installed
// machine product. The MSI marker can be "manual" on consecutive installs.
// A change to any value in this machine-only Products key conservatively
// invalidates the preview. Neither the timestamp nor the marker authorizes
// the caller or replaces verification of the product and stopped service.
func MachineGenerationSnapshot(productCode string) (string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, generationKey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", err
	}
	stamp, err := machineGenerationSnapshot(key, productCode)
	return stamp, errors.Join(err, key.Close())
}

func machineGenerationSnapshot(key registry.Key, productCode string) (string, error) {
	before, err := key.Stat()
	if err != nil {
		return "", err
	}
	value, err := readGeneration(key, productCode)
	if err != nil {
		return "", err
	}
	after, err := key.Stat()
	if err != nil {
		return "", err
	}
	if !before.ModTime().Equal(after.ModTime()) {
		return "", ErrMachineOwnerMismatch
	}
	return value + "/" + after.ModTime().UTC().Format(time.RFC3339Nano), nil
}
