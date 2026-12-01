//go:build windows

package layout

import "golang.org/x/sys/windows"

// RemovedMSIData resolves the production user-data layout after the caller has
// verified that Windows Installer removed the last product in directory.
func RemovedMSIData(directory string) (Layout, error) {
	resolver := defaultResolver()
	resolver.userConfigDir = func() (string, error) {
		return windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, 0)
	}
	resolver.userCacheDir = func() (string, error) {
		return windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	}
	return dataPaths(resolver, Namespace{}, directory, ModeInstalled)
}
