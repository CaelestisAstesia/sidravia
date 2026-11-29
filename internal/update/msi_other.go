//go:build !windows

package update

func runMSIWorker(_ []string) (bool, error) { return false, nil }
