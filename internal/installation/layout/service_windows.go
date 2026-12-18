package layout

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// ResolveServiceData is a read-only snapshot for the verified Sidravia
// virtual service account. The caller must first check the service identity.
// It does not establish safe handles for subsequent writes.
func ResolveServiceData(operator string) (paths Layout, result error) {
	var token windows.Token
	// SHGetKnownFolderPath requires a real token handle, not the query-only
	// process token pseudo-handle. Never create or load a profile here.
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_IMPERSONATE|windows.TOKEN_DUPLICATE, &token); err != nil {
		return Layout{}, err
	}
	defer func() { result = errors.Join(result, token.Close()) }()
	profile, err := token.GetUserProfileDirectory()
	if err != nil {
		return Layout{}, err
	}
	local, err := token.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return Layout{}, err
	}
	system, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return Layout{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return Layout{}, err
	}
	paths, err = serviceDataPaths(system, profile, local, filepath.Dir(exe), operator)
	if err != nil {
		return Layout{}, err
	}
	root := filepath.VolumeName(local) + "\\"
	drive, err := windows.UTF16PtrFromString(root)
	if err != nil || windows.GetDriveType(drive) != windows.DRIVE_FIXED {
		return Layout{}, errors.Join(windows.ERROR_ACCESS_DENIED, err)
	}
	current := root
	for _, component := range strings.Split(local[len(root):], "\\") {
		current = filepath.Join(current, component)
		if err := checkServicePath(current, true, false); err != nil {
			return Layout{}, err
		}
	}
	for _, dir := range []string{filepath.Dir(paths.RuntimeInfoPath), filepath.Dir(filepath.Dir(paths.ConfigurationsPath)), filepath.Dir(paths.ConfigurationsPath), filepath.Dir(paths.DaemonLogPath)} {
		if err := checkServicePath(dir, true, true); err != nil {
			return Layout{}, err
		}
	}
	for _, file := range []string{paths.PreviousCatalog(true), paths.ConfigurationsPath, paths.DaemonLogPath, paths.RuntimeInfoPath} {
		if err := checkServicePath(file, false, true); err != nil {
			return Layout{}, err
		}
	}
	return paths, nil
}

func serviceDataPaths(system, profile, local, exeDir, operator string) (Layout, error) {
	if !filepath.IsAbs(system) || len(filepath.VolumeName(system)) != 2 ||
		!strings.EqualFold(profile, filepath.Join(system, "ServiceProfiles", "Sidravia")) ||
		!strings.EqualFold(local, filepath.Join(profile, "AppData", "Local")) ||
		!filepath.IsAbs(exeDir) {
		return Layout{}, windows.ERROR_ACCESS_DENIED
	}
	dir := func() (string, error) { return local, nil }
	sid, err := windows.StringToSid(operator)
	if err != nil || sid.String() != operator {
		return Layout{}, windows.ERROR_ACCESS_DENIED
	}
	paths, err := dataPaths(osResolver{userConfigDir: dir, userCacheDir: dir}, Namespace{}, exeDir, ModeInstalled)
	if err != nil {
		return Layout{}, err
	}
	// The virtual account outlives a grant. Only the operator's own catalog
	// holds references to their credentials. Never claim an unscoped catalog.
	paths.ConfigurationsPath = OperatorCatalog(filepath.Dir(paths.ConfigurationsPath), operator)
	return paths, nil
}

// OperatorCatalog locates a verified operator's catalog below the service root.
func OperatorCatalog(root, sid string) string {
	return filepath.Join(root, "operators", sid, ConfigurationsFileName)
}

func checkServicePath(path string, directory, optional bool) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attr, err := windows.GetFileAttributes(name)
	if optional && (errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND)) {
		return nil
	}
	if err != nil {
		return err
	}
	if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (attr&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory {
		return windows.ERROR_ACCESS_DENIED
	}
	return nil
}
