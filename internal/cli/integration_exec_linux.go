//go:build linux

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"sidravia/internal/background/management"
	"sidravia/internal/installation/shellintegration"
)

// Linux packages currently deliver only CTL and the daemon. Keep this call
// available until those packages ship the independent manager.
func invokeInstallationManager(ctx context.Context, args []string) ([]byte, error) {
	path, err := os.Executable()
	if err != nil {
		return nil, integrationFailure("无法确定安装位置。", err)
	}
	result, err := management.RunIntegration(ctx, filepath.Dir(path), shellintegration.Operation(strings.Join(args, " ")), "")
	data, encodeErr := json.Marshal(result)
	return data, errors.Join(err, encodeErr)
}
