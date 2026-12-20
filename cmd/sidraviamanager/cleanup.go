package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"

	"sidravia"
	"sidravia/internal/background/daemonctl"
	"sidravia/internal/background/management"
)

func runCleanup(ctx context.Context, args []string, out io.Writer) int {
	identity, err := daemonctl.NewIdentity(sidravia.ProductVersion, BuildID)
	if err != nil {
		return writeCleanup(out, management.CleanupResult{Version: 1, Code: "cleanup_identity_failed"}, 1)
	}
	if len(args) == 1 && args[0] == "status" {
		return writeCleanup(out, management.Cleanup(ctx, identity, "", false), 1)
	}
	if len(args) == 3 && args[0] == "apply" && args[1] == "--confirm" && len(args[2]) == 64 {
		if _, err := hex.DecodeString(args[2]); err == nil {
			return writeCleanup(out, management.Cleanup(ctx, identity, args[2], true), 1)
		}
	}
	return writeCleanup(out, management.CleanupResult{Version: 1, Code: "invalid_arguments"}, 2)
}

func writeCleanup(out io.Writer, result management.CleanupResult, failureExit int) int {
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return 1
	}
	if !result.OK {
		return failureExit
	}
	return 0
}
