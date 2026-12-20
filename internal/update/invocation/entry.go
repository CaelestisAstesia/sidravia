// Package invocation classifies updater process admission without loading updater implementations.
package invocation

import "runtime"

// CheckInCTL runs discovery in the existing CTL process without launching the updater.
func CheckInCTL(args []string) bool {
	return len(args) > 0 && args[0] == "check" && (runtime.GOOS == "linux" || runtime.GOOS == "windows")
}

// ReadOnly is shared with process entry points so status remains queryable
// during maintenance. Invalid arguments still reach the ordinary parser.
func ReadOnly(args []string) bool {
	return len(args) == 0 || args[0] == "status" || args[0] == "version" || args[0] == "help" || args[0] == "--help"
}

const WorkerVerb = "msi-run-internal"

func Worker(args []string) bool {
	return runtime.GOOS == "windows" && len(args) != 0 && args[0] == WorkerVerb
}
