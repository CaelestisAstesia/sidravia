//go:build !windows

package startgate

func CheckDaemonRun() error { return CheckRun() }
