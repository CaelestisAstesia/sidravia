//go:build !windows

package layout

func msiInstallation(string) (Installation, error) { return Installation{}, nil }
