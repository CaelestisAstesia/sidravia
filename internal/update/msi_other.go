//go:build !windows

package update

import "context"

func runMSIWorker(_ context.Context, _ []string) (bool, error) { return false, nil }
