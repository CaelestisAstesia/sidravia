//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"

	"sidravia/internal/installation/msi"
)

func main() {
	if len(os.Args) != 3 || (os.Args[1] != "prepare" && os.Args[1] != "commit") {
		os.Exit(2)
	}
	base, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		os.Exit(3)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		os.Exit(4)
	}
	var session uint32
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session); err != nil {
		os.Exit(5)
	}
	directory := filepath.Join(base, "Programs", "Sidravia")
	inventory, inventoryErr := msi.Inventory(directory)
	_, fileErr := os.Stat(filepath.Join(directory, "sidraviamanager.exe"))
	data := map[string]any{
		"product": os.Args[2], "sid": user.User.Sid.String(), "session": session,
		"elevated": windows.GetCurrentProcessToken().IsElevated(),
		"products": inventory, "managerFilePresent": fileErr == nil,
	}
	if inventoryErr != nil {
		data["inventoryError"] = inventoryErr.Error()
	}
	record, err := json.Marshal(data)
	if err != nil {
		os.Exit(6)
	}
	if err := os.WriteFile(filepath.Join(base, "Sidravia-probe-"+os.Args[1]+".json"), record, 0600); err != nil {
		os.Exit(7)
	}
}
