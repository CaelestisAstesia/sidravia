//go:build !windows

package startgate

func AcquireDaemonRun() (func(), error) { return AcquireRun() }
