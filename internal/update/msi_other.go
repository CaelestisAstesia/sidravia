//go:build !windows

package update

import "context"

func runMSIWorker(_ []string) (bool, error) { return false, nil }

func readMSIStatus(context.Context, string, string) (any, string, error) { return nil, "", nil }
