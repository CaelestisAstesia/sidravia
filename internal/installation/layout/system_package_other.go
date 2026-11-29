//go:build !linux

package layout

func systemPackage(string) (string, bool, error) { return "", false, nil }
