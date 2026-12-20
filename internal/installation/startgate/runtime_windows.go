//go:build windows

package startgate

import (
	"context"
	"os"

	"sidravia/internal/background/launch"
	"sidravia/internal/installation/layout"
)

// CheckDaemonRun checks or consumes a pending recovery permit before the
// daemon can obtain its independent application lease.
func CheckDaemonRun() error {
	release, err := AcquireStart()
	if err != nil {
		return err
	}
	defer release()
	namespace, err := layout.NewNamespace(os.Getenv(launch.EnvNamespace))
	if err != nil {
		return err
	}
	target, err := layout.ResolveNamespace(namespace)
	if err != nil {
		return err
	}
	operation := os.Getenv(launch.EnvMSIRecoveryOperation)
	if operation != "" && os.Getenv(launch.EnvSkipAutoLogin) != "1" {
		return ErrSessionRecoverySuperseded
	}
	return admitSessionRecovery(context.Background(), target, operation)
}
