package daemon

import (
	"sidravia/internal/background/launch"
	"testing"
)

func TestSystemdInheritedEnvironment(t *testing.T) {
	t.Setenv(launch.EnvNamespace, "")
	t.Setenv(launch.EnvDesktopOwnerPID, "")
	t.Setenv(launch.EnvMode, "systemd")
	for _, key := range []string{launch.EnvSessionMode, launch.EnvMSIRecoveryOperation} {
		t.Setenv(key, "invalid")
		opts, err := launchFromEnvironment()
		if err != nil || opts.SessionMode != "" || opts.MSIRecoveryOperation != "" {
			t.Fatal(key, err)
		}
		opts.SessionMode = "invalid"
		if opts.Validate() == nil {
			t.Fatal("accepted explicit invalid session")
		}
	}
	t.Setenv(launch.EnvMode, "headless")
	if _, err := launchFromEnvironment(); err == nil {
		t.Fatal("ignored invalid headless settings")
	}
}
