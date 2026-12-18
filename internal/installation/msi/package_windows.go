//go:build windows

package msi

import (
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	msiOpenDatabase     = msiDLL.NewProc("MsiOpenDatabaseW")
	msiDatabaseOpenView = msiDLL.NewProc("MsiDatabaseOpenViewW")
	msiViewExecute      = msiDLL.NewProc("MsiViewExecute")
	msiViewFetch        = msiDLL.NewProc("MsiViewFetch")
	msiRecordGetString  = msiDLL.NewProc("MsiRecordGetStringW")
	msiCloseHandle      = msiDLL.NewProc("MsiCloseHandle")
)

// ReadPackage reads the product identity from a per-user Sidravia MSI.
func ReadPackage(path string) (Product, error) {
	return PerUser.ReadPackage(path)
}

// ReadPackage accepts only an MSI authored for this installation scope.
func (s Scope) ReadPackage(path string) (Product, error) {
	f, err := s.family()
	if err != nil {
		return Product{}, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var database, view, record uint32
	if err := msiCall(msiOpenDatabase, uintptr(unsafe.Pointer(msiString(path))), 0, uintptr(unsafe.Pointer(&database))); err != nil {
		return Product{}, err
	}
	defer msiCloseHandle.Call(uintptr(database))
	query := "SELECT `Property`, `Value` FROM `Property` WHERE `Property` = 'ProductCode' OR `Property` = 'ProductVersion' OR `Property` = 'UpgradeCode' OR `Property` = 'ALLUSERS' OR `Property` = 'MSIINSTALLPERUSER'"
	if err := msiCall(msiDatabaseOpenView, uintptr(database), uintptr(unsafe.Pointer(msiString(query))), uintptr(unsafe.Pointer(&view))); err != nil {
		return Product{}, err
	}
	defer msiCloseHandle.Call(uintptr(view))
	if err := msiCall(msiViewExecute, uintptr(view), 0); err != nil {
		return Product{}, err
	}
	fields := map[string]string{}
	for {
		err := msiCall(msiViewFetch, uintptr(view), uintptr(unsafe.Pointer(&record)))
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			break
		}
		if err != nil {
			return Product{}, err
		}
		name, nameErr := msiField(record, 1)
		value, valueErr := msiField(record, 2)
		msiCloseHandle.Call(uintptr(record))
		if err := errors.Join(nameErr, valueErr); err != nil {
			return Product{}, err
		}
		fields[name] = value
	}
	return f.packageProduct(fields)
}

func (f family) packageProduct(fields map[string]string) (Product, error) {
	_, hasPerUser := fields["MSIINSTALLPERUSER"]
	product := Product{Code: fields["ProductCode"], Version: fields["ProductVersion"]}
	if !product.Valid() || fields["UpgradeCode"] != f.upgradeCode || fields["ALLUSERS"] != f.allUsers || hasPerUser {
		return Product{}, errors.New("unexpected MSI identity or installation scope")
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
