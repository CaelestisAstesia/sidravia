package environment

import (
	"errors"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

// ReadSystemHostInformation reads the local name and Darwin kernel release
// without launching platform utilities.
func ReadSystemHostInformation() (SystemHostInformation, error) {
	name, err := os.Hostname()
	if err != nil {
		return SystemHostInformation{}, err
	}
	release, err := unix.Sysctl("kern.osrelease")
	if err != nil {
		return SystemHostInformation{}, err
	}
	if name == "" || release == "" {
		return SystemHostInformation{}, errors.New("macOS host name or kernel release is empty")
	}
	return SystemHostInformation{
		HostName: name, OperatingSystemFamily: "Darwin",
		OperatingSystemRelease: release, MachineArchitecture: runtime.GOARCH,
	}, nil
}
