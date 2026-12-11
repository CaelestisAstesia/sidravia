//go:build !linux

package layout

func IsSidraviaFlatpak(string) bool { return false }
