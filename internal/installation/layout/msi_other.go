//go:build !windows

package layout

func msiProfile(string) (string, error) { return "", nil }
