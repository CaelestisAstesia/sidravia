//go:build windows

package startgate

import (
	"context"
	"os"

	"sidravia/internal/background/launch"
	"sidravia/internal/installation/layout"
)

func AcquireRun() (func(), error) {
	release, err := AcquireStart()
	if err != nil {
		return nil, err
	}
	release()
	return func() {}, nil
}

// AcquireDaemonRun checks or consumes a pending recovery permit before the
// daemon can obtain its independent application lease.
func AcquireDaemonRun() (func(), error) {
	release, err := AcquireStart()
	if err != nil {
		return nil, err
	}
	defer release()
	namespace, err := layout.NewNamespace(os.Getenv(launch.EnvNamespace))
	if err != nil {
		return nil, err
	}
	target, err := layout.ResolveNamespace(namespace)
	if err != nil {
		return nil, err
	}
	operation := os.Getenv(launch.EnvMSIRecoveryOperation)
	if operation != "" && os.Getenv(launch.EnvSkipAutoLogin) != "1" {
		return nil, ErrSessionRecoverySuperseded
	}
	if err := admitSessionRecovery(context.Background(), target, operation); err != nil {
		return nil, err
	}
	return func() {}, nil
}
