//go:build !windows

package layout

func (Installation) UsesMachineService() (bool, error) { return false, nil }

func msiInstallation(string) (Installation, error) { return Installation{}, nil }
