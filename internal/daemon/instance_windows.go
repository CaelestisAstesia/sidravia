//go:build windows

package daemon

import (
	"errors"
	"os"

	"sidravia/internal/background/instancelock"
	launchcontract "sidravia/internal/background/launch"
	host "sidravia/internal/daemon/internal/endpoint"
)

func acquireUserInstance() (func() error, error) {
	options, err := launchcontract.Parse(os.Getenv(launchcontract.EnvMode),
		os.Getenv(launchcontract.EnvDesktopOwnerPID), os.Getenv(launchcontract.EnvNamespace))
	if err != nil {
		return nil, err
	}
	if options.Namespace != "" {
		return func() error { return nil }, nil
	}
	release, err := instancelock.Acquire()
	if errors.Is(err, instancelock.ErrBusy) {
		return nil, host.ErrAlreadyRunning
	}
	return release, err
}

func configureServiceSwitch(*launchcontract.Options, defaultPaths) error { return nil }
