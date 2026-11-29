//go:build windows

// This temporary validation fixture installs only an owned, root-enumerated
// device with the signed inbox KM-TEST loopback driver.
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: loopback <owned-device-marker>")
		os.Exit(2)
	}
	if err := installLoopback(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func installLoopback(marker string) (result error) {
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("ownership marker is not new: %v", err)
	}
	root, err := windows.GetWindowsDirectory()
	if err != nil {
		return err
	}
	inf := filepath.Join(root, "INF", "netloop.inf")
	if _, err := os.Stat(inf); err != nil {
		return fmt.Errorf("inbox loopback INF: %w", err)
	}
	install := windows.NewLazySystemDLL("newdev.dll").NewProc("DiInstallDevice")
	if err := install.Find(); err != nil {
		return err
	}
	class, err := windows.GUIDFromString("{4d36e972-e325-11ce-bfc1-08002be10318}")
	if err != nil {
		return err
	}
	set, err := windows.SetupDiCreateDeviceInfoListEx(&class, 0, "")
	if err != nil {
		return err
	}
	defer set.Close()
	name := fmt.Sprintf("SidraviaObserverTest%d", os.Getpid())
	device, err := set.CreateDeviceInfo(name, &class, "Sidravia observer CI disposable loopback", 0, windows.DICD_GENERATE_ID)
	if err != nil {
		return err
	}
	hardware, err := windows.UTF16FromString("*MSLOOP")
	if err != nil {
		return err
	}
	multi := make([]byte, 2*(len(hardware)+1))
	for index, value := range hardware {
		binary.LittleEndian.PutUint16(multi[2*index:], value)
	}
	if err := set.SetDeviceRegistryProperty(device, windows.SPDRP_HARDWAREID, multi); err != nil {
		return err
	}
	params, err := set.DeviceInstallParams(device)
	if err != nil {
		return err
	}
	if err := params.SetDriverPath(inf); err != nil {
		return err
	}
	params.Flags |= windows.DI_ENUMSINGLEINF | windows.DI_QUIETINSTALL
	if err := set.SetDeviceInstallParams(device, params); err != nil {
		return err
	}
	if err := set.BuildDriverInfoList(device, windows.SPDIT_COMPATDRIVER); err != nil {
		return err
	}
	driver, err := set.EnumDriverInfo(device, windows.SPDIT_COMPATDRIVER, 0)
	if err != nil {
		return fmt.Errorf("no compatible inbox loopback driver: %w", err)
	}
	if !strings.EqualFold(driver.ProviderName(), "Microsoft") {
		return fmt.Errorf("unexpected inbox loopback provider %q", driver.ProviderName())
	}
	keep := false
	defer func() {
		if !keep {
			remove := windows.RemoveDeviceParams{
				ClassInstallHeader: *windows.MakeClassInstallHeader(windows.DIF_REMOVE),
				Scope:              windows.DI_REMOVEDEVICE_GLOBAL,
			}
			if err := set.SetClassInstallParams(device, &remove.ClassInstallHeader, uint32(unsafe.Sizeof(remove))); err != nil {
				result = errors.Join(result, fmt.Errorf("prepare removal of owned test device: %w", err))
				return
			}
			if err := set.CallClassInstaller(windows.DIF_REMOVE, device); err != nil {
				result = errors.Join(result, fmt.Errorf("remove owned test device: %w", err))
			}
		}
	}()
	if err := set.CallClassInstaller(windows.DIF_REGISTERDEVICE, device); err != nil {
		return err
	}
	id, err := set.DeviceInstanceID(device)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(strings.ToUpper(id), "ROOT\\"+strings.ToUpper(name)+"\\") {
		return fmt.Errorf("unexpected fixture device instance %q", id)
	}
	file, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := fmt.Fprintln(file, id)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	var reboot int32
	ok, _, callErr := install.Call(0, uintptr(set), uintptr(unsafe.Pointer(device)),
		uintptr(unsafe.Pointer(driver)), 0, uintptr(unsafe.Pointer(&reboot)))
	if ok == 0 {
		return fmt.Errorf("install inbox driver on the owned device only: %w", callErr)
	}
	if reboot != 0 {
		return errors.New("inbox loopback adapter would require a reboot")
	}
	keep = true
	fmt.Println(id)
	return nil
}
