//go:build windows

package msi

import (
	"encoding/hex"
	"errors"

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
