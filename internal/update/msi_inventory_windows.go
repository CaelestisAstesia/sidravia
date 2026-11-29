//go:build windows

package update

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
	msiUpgradeCode      = "{54EBA942-659C-4599-B4C0-5099F2DF81E6}"
	msiUpdaterComponent = "{C1D64937-EDD0-5E83-91CA-46D7BDDFE4ED}"
	msiUserManaged      = 1
	msiUserUnmanaged    = 2
	msiMachine          = 4
	msiUnknownProduct   = 1605
	msiFeatureLocal     = 3
	msiFeatureAbsent    = 2
)

var (
	msiDLL               = windows.NewLazySystemDLL("msi.dll")
	msiOpenDatabase      = msiDLL.NewProc("MsiOpenDatabaseW")
	msiDatabaseOpenView  = msiDLL.NewProc("MsiDatabaseOpenViewW")
	msiViewExecute       = msiDLL.NewProc("MsiViewExecute")
	msiViewFetch         = msiDLL.NewProc("MsiViewFetch")
	msiRecordGetString   = msiDLL.NewProc("MsiRecordGetStringW")
	msiCloseHandle       = msiDLL.NewProc("MsiCloseHandle")
	msiEnumClients       = msiDLL.NewProc("MsiEnumClientsExW")
	msiEnumRelated       = msiDLL.NewProc("MsiEnumRelatedProductsW")
	msiGetProductInfo    = msiDLL.NewProc("MsiGetProductInfoExW")
	msiQueryFeatureState = msiDLL.NewProc("MsiQueryFeatureStateExW")
)

type msiProduct struct {
	Code    string `json:"code"`
	Version string `json:"version"`
}

func (p msiProduct) valid() bool {
	guid, err := windows.GUIDFromString(p.Code)
	_, versionOK := msiVersion(p.Version)
	return err == nil && guid != (windows.GUID{}) && guid.String() == p.Code && versionOK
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

func readMSIPackage(path string) (msiProduct, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var database, view, record uint32
	if err := msiCall(msiOpenDatabase, uintptr(unsafe.Pointer(msiString(path))), 0, uintptr(unsafe.Pointer(&database))); err != nil {
		return msiProduct{}, err
	}
	defer msiCloseHandle.Call(uintptr(database))
	query := "SELECT `Property`, `Value` FROM `Property` WHERE `Property` = 'ProductCode' OR `Property` = 'ProductVersion' OR `Property` = 'UpgradeCode' OR `Property` = 'ALLUSERS'"
	if err := msiCall(msiDatabaseOpenView, uintptr(database), uintptr(unsafe.Pointer(msiString(query))), uintptr(unsafe.Pointer(&view))); err != nil {
		return msiProduct{}, err
	}
	defer msiCloseHandle.Call(uintptr(view))
	if err := msiCall(msiViewExecute, uintptr(view), 0); err != nil {
		return msiProduct{}, err
	}
	fields := map[string]string{}
	for {
		err := msiCall(msiViewFetch, uintptr(view), uintptr(unsafe.Pointer(&record)))
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			break
		}
		if err != nil {
			return msiProduct{}, err
		}
		name, nameErr := msiField(record, 1)
		value, valueErr := msiField(record, 2)
		msiCloseHandle.Call(uintptr(record))
		if err := errors.Join(nameErr, valueErr); err != nil {
			return msiProduct{}, err
		}
		fields[name] = value
	}
	product := msiProduct{Code: fields["ProductCode"], Version: fields["ProductVersion"]}
	if !product.valid() || fields["UpgradeCode"] != msiUpgradeCode || fields["ALLUSERS"] != "" {
		return msiProduct{}, errors.New("unexpected MSI identity or installation scope")
	}
	return product, nil
}

func msiField(record, field uint32) (string, error) {
	var buffer [1024]uint16
	n := uint32(len(buffer))
	err := msiCall(msiRecordGetString, uintptr(record), uintptr(field),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&n)))
	return windows.UTF16ToString(buffer[:]), err
}

func msiInfo(code string, scope uintptr, name string) (string, error) {
	var buffer [32768]uint16
	n := uint32(len(buffer))
	err := msiCall(msiGetProductInfo, uintptr(unsafe.Pointer(msiString(code))), 0, scope, uintptr(unsafe.Pointer(msiString(name))),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(unsafe.Pointer(&n)))
	return windows.UTF16ToString(buffer[:]), err
}

func msiFeature(code, name string) (uint32, error) {
	var state uint32
	err := msiCall(msiQueryFeatureState, uintptr(unsafe.Pointer(msiString(code))), 0, msiUserUnmanaged,
		uintptr(unsafe.Pointer(msiString(name))), uintptr(unsafe.Pointer(&state)))
	return state, err
}

func msiRegistration(code, directory string) (msiProduct, bool, error) {
	// A ProductCode is passed to msiexec without a context argument. Refuse
	// collisions in any other context that this Windows Installer client can see.
	for _, scope := range []uintptr{msiUserManaged, msiMachine} {
		if _, err := msiInfo(code, scope, "State"); !errors.Is(err, syscall.Errno(msiUnknownProduct)) {
			return msiProduct{}, false, errors.Join(errors.New("MSI registration has another context"), err)
		}
	}
	state, err := msiInfo(code, msiUserUnmanaged, "State")
	if errors.Is(err, syscall.Errno(msiUnknownProduct)) {
		return msiProduct{}, false, nil
	}
	if err != nil {
		return msiProduct{}, false, err
	}
	location, locationErr := msiInfo(code, msiUserUnmanaged, "InstallLocation")
	version, versionErr := msiInfo(code, msiUserUnmanaged, "VersionString")
	product := msiProduct{Code: code, Version: version}
	if err := errors.Join(locationErr, versionErr); err != nil {
		return msiProduct{}, false, err
	}
	if state != "5" || !product.valid() || location == "" || !strings.EqualFold(filepath.Clean(location), directory) {
		return msiProduct{}, false, errors.New("MSI registration is not an installed Sidravia product at this location")
	}
	return product, true, nil
}

func msiInventory(directory string) (map[string]msiProduct, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	installed := make(map[string]msiProduct)
	for index := 0; ; index++ {
		var buffer [39]uint16
		err := msiCall(msiEnumRelated, uintptr(unsafe.Pointer(msiString(msiUpgradeCode))), 0, uintptr(index), uintptr(unsafe.Pointer(&buffer[0])))
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			return installed, verifyMSIComponentClients(installed)
		}
		if err != nil {
			return nil, err
		}
		code := windows.UTF16ToString(buffer[:])
		instance, found, err := msiRegistration(code, directory)
		if err != nil || !found {
			return nil, errors.Join(fmt.Errorf("ambiguous MSI family registration %s", code), err)
		}
		installed[code] = instance
	}
}

func msiHasDesktop(product msiProduct) (bool, error) {
	core, coreErr := msiFeature(product.Code, "Core")
	desktop, desktopErr := msiFeature(product.Code, "Desktop")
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
func verifyMSIComponentClients(installed map[string]msiProduct) error {
	clients := make(map[string]bool)
	for index := 0; ; index++ {
		var code [39]uint16
		err := msiCall(msiEnumClients, uintptr(unsafe.Pointer(msiString(msiUpdaterComponent))),
			0, msiUserUnmanaged, uintptr(index), uintptr(unsafe.Pointer(&code[0])), 0, 0, 0)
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
