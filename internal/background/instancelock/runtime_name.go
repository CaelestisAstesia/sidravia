package instancelock

import (
	"strings"

	productlayout "sidravia/internal/installation/layout"
)

const runtimeMutexPrefix = "Local\\Sidravia-"

// RuntimeMutexName returns the Windows daemon host's local mutex name.
func RuntimeMutexName(sid string, namespace productlayout.Namespace) string {
	name := runtimeMutexPrefix + sid
	if value := namespace.String(); value != "" {
		name += "-ns-" + strings.ToLower(value)
	}
	return name
}

// RuntimeLockPath returns the path of the POSIX daemon host's per-layout lock.
func RuntimeLockPath(runtimeInfoPath string) string {
	return runtimeInfoPath + ".lock"
}
