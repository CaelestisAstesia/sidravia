//go:build windows

// Package msi reads native Windows Installer product and component ownership.
package msi

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	msiUserManaged    = 1
	msiUserUnmanaged  = 2
	msiMachine        = 4
	msiUnknownProduct = 1605
	msiFeatureLocal   = 3
	msiFeatureAbsent  = 2
)

var (
	msiDLL               = windows.NewLazySystemDLL("msi.dll")
	msiEnumProducts      = msiDLL.NewProc("MsiEnumProductsExW")
	msiEnumClients       = msiDLL.NewProc("MsiEnumClientsExW")
	msiEnumRelated       = msiDLL.NewProc("MsiEnumRelatedProductsW")
	msiGetProductInfo    = msiDLL.NewProc("MsiGetProductInfoExW")
	msiQueryFeatureState = msiDLL.NewProc("MsiQueryFeatureStateExW")
)

// Scope selects the Windows Installer context and matching Sidravia family.
// Existing package-level entry points remain restricted to per-user installs.
type Scope uint8

const (
	PerUser Scope = iota + 1
	PerMachine
)

type family struct {
	context          uintptr
	upgradeCode      string
	updaterComponent string
	allUsers         string
}

func (s Scope) family() (family, error) {
	switch s {
	case PerUser:
		return family{
			context:          msiUserUnmanaged,
			upgradeCode:      "{54EBA942-659C-4599-B4C0-5099F2DF81E6}",
			updaterComponent: "{C1D64937-EDD0-5E83-91CA-46D7BDDFE4ED}",
		}, nil
	case PerMachine:
		return family{
			context:          msiMachine,
			upgradeCode:      "{F9DA4892-E480-5FEF-AA84-E438BBFABC88}",
			updaterComponent: "{008256EF-5ED1-55B7-9F51-ABD3942E0140}",
			allUsers:         "1",
		}, nil
	default:
		return family{}, errors.New("invalid MSI installation scope")
	}
}

// Product identifies a version within a Sidravia MSI family.
type Product struct {
	Code    string `json:"code"`
	Version string `json:"version"`
}

// Valid checks the canonical ProductCode and Windows Installer version.
func (p Product) Valid() bool {
	guid, err := windows.GUIDFromString(p.Code)
	_, versionOK := msiVersion(p.Version)
	return err == nil && guid != (windows.GUID{}) && guid.String() == p.Code && versionOK
}

// OlderThan compares two valid Windows Installer versions.
func (p Product) OlderThan(other Product) bool {
	current, currentOK := msiVersion(p.Version)
	target, targetOK := msiVersion(other.Version)
	return currentOK && targetOK && current < target
}

// Installer compares only the first three fields, with 8, 8 and 16 bits respectively.
func msiVersion(value string) (uint32, bool) {
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return 0, false
	}
	var version uint32
	for i, bits := range []int{8, 8, 16} {
		field, err := strconv.ParseUint(parts[i], 10, bits)
		if err != nil || strconv.FormatUint(field, 10) != parts[i] {
			return 0, false
		}
		version = (version << bits) | uint32(field)
	}
	return version, true
}

//go:uintptrescapes
func msiCall(proc *windows.LazyProc, args ...uintptr) error {
	code, _, _ := proc.Call(args...)
	if code == 0 {
		return nil
	}
	return syscall.Errno(code)
}

func msiString(s string) *uint16 {
	// Inputs are fixed properties, validated GUIDs and absolute OS paths. None
	// can contain a NUL. The caller passes the pointer to a single syscall.
	return windows.StringToUTF16Ptr(s)
}

func msiInfo(code string, scope uintptr, name string) (string, error) {
	var buffer [32768]uint16
	n := uint32(len(buffer))
	err := msiCall(msiGetProductInfo, uintptr(unsafe.Pointer(msiString(code))), 0, scope, uintptr(unsafe.Pointer(msiString(name))),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&n)))
	return windows.UTF16ToString(buffer[:]), err
}

func (f family) msiFeature(code, name string) (uint32, error) {
	var state uint32
	err := msiCall(msiQueryFeatureState, uintptr(unsafe.Pointer(msiString(code))), 0, f.context,
		uintptr(unsafe.Pointer(msiString(name))), uintptr(unsafe.Pointer(&state)))
	return state, err
}

// Registration checks an exact ProductCode in the current user context.
func Registration(code, directory string) (Product, bool, error) {
	return PerUser.Registration(code, directory)
}

// Registration checks the exact ProductCode and rejects other visible contexts.
func (s Scope) Registration(code, directory string) (Product, bool, error) {
	f, err := s.family()
	if err != nil {
		return Product{}, false, err
	}
	// Under LocalSystem, a per-user State query can return the machine
	// registration. Enumerate the other visible contexts directly instead.
	const visible = msiUserManaged | msiUserUnmanaged | msiMachine
	err = msiCall(msiEnumProducts, uintptr(unsafe.Pointer(msiString(code))), 0, visible&^f.context, 0, 0, 0, 0, 0)
	if err == nil {
		return Product{}, false, errors.New("MSI registration has another context")
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
		return Product{}, false, fmt.Errorf("cannot check MSI registration contexts: %w", err)
	}
	state, err := msiInfo(code, f.context, "State")
	if errors.Is(err, syscall.Errno(msiUnknownProduct)) {
		return Product{}, false, nil
	}
	if err != nil {
		return Product{}, false, err
	}
	location, locationErr := msiInfo(code, f.context, "InstallLocation")
	version, versionErr := msiInfo(code, f.context, "VersionString")
	product := Product{Code: code, Version: version}
	if err := errors.Join(locationErr, versionErr); err != nil {
		return Product{}, false, err
	}
	if state != "5" || !product.Valid() || location == "" || !strings.EqualFold(filepath.Clean(location), directory) {
		return Product{}, false, errors.New("MSI registration is not an installed Sidravia product at this location")
	}
	return product, true, nil
}

// Inventory lists active family registrations and confirms their shared updater component.
func Inventory(directory string) (map[string]Product, error) {
	return PerUser.Inventory(directory)
}

// Inventory checks family registrations and updater ownership in this scope.
func (s Scope) Inventory(directory string) (map[string]Product, error) {
	f, err := s.family()
	if err != nil {
		return nil, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	installed := make(map[string]Product)
	for index := 0; ; index++ {
		var buffer [39]uint16
		err := msiCall(msiEnumRelated, uintptr(unsafe.Pointer(msiString(f.upgradeCode))), 0, uintptr(index), uintptr(unsafe.Pointer(&buffer[0])))
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			break
		}
		if err != nil {
			return nil, err
		}
		code := windows.UTF16ToString(buffer[:])
		instance, found, err := s.Registration(code, directory)
		if err != nil || !found {
			return nil, errors.Join(fmt.Errorf("ambiguous MSI family registration %s", code), err)
		}
		installed[code] = instance
	}
	if err := f.verifyMSIComponentClients(installed); err != nil {
		return nil, err
	}
	// A different ProductCode can still belong to a conflicting installation.
	// Check only the machine and the current user, never other users' products.
	if len(installed) > 0 {
		other := PerMachine
		if s == PerMachine {
			other = PerUser
		}
		opposite, err := other.family()
		if err != nil {
			return nil, err
		}
		if err := opposite.verifyMSIComponentClients(nil); err != nil {
			return nil, fmt.Errorf("cannot exclude conflicting MSI installation scope: %w", err)
		}
	}
	return installed, nil
}

// HasDesktop checks the registered Core and Desktop feature states.
func HasDesktop(product Product) (bool, error) {
	return PerUser.HasDesktop(product)
}

// HasDesktop checks Core and Desktop in this scope.
func (s Scope) HasDesktop(product Product) (bool, error) {
	f, err := s.family()
	if err != nil {
		return false, err
	}
	core, coreErr := f.msiFeature(product.Code, "Core")
	desktop, desktopErr := f.msiFeature(product.Code, "Desktop")
	if err := errors.Join(coreErr, desktopErr); err != nil {
		return false, err
	}
	if core != msiFeatureLocal || (desktop != msiFeatureLocal && desktop != msiFeatureAbsent) {
		return false, errors.New("unexpected MSI feature state")
	}
	return desktop == msiFeatureLocal, nil
}

// The updater component is shared by the two feature selections and versions.
// Windows Installer can retain component clients whose product is unregistered.
func (f family) verifyMSIComponentClients(installed map[string]Product) error {
	clients := make(map[string]bool)
	for index := 0; ; index++ {
		var code [39]uint16
		err := msiCall(msiEnumClients, uintptr(unsafe.Pointer(msiString(f.updaterComponent))),
			0, f.context, uintptr(index), uintptr(unsafe.Pointer(&code[0])), 0, 0, 0)
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) || errors.Is(err, syscall.Errno(1607)) {
			break
		}
		if err != nil {
			return err
		}
		value := windows.UTF16ToString(code[:])
		if _, known := installed[value]; !known || clients[value] {
			return errors.New("unexpected MSI component client")
		}
		clients[value] = true
	}
	if len(clients) != len(installed) {
		return errors.New("MSI registration lacks a shared core component")
	}
	return nil
}
