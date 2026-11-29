//go:build linux

package daemonctl

import "sidravia/internal/process/linuxproc"

func desktopOwnerRunning(pid int, start string) (bool, error) {
	return linuxproc.GenerationRunning(pid, start)
}

func desktopBootstrapSupported() bool { return true }

func desktopDaemonExecutable(pid int) (string, error) {
	process, err := linuxproc.Observe(pid)
	if err != nil {
		return "", err
	}
	return process.Executable, process.Close()
}
