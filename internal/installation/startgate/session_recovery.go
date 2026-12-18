package startgate

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"sidravia/internal/document/jsondoc"
	"sidravia/internal/document/securefile"
	"sidravia/internal/installation/change"
	"sidravia/internal/installation/layout"
)

const sessionRecoveryLimit = 32 << 10

var ErrSessionRecoverySuperseded = errors.New("update session recovery no longer owns daemon startup")

type sessionRecoveryPermit struct {
	OperationID string `json:"operationId"`
	Directory   string `json:"directory"`
}

// ArmSessionRecovery is called only by the installer while holding the
// installation gate. A dormant receipt cannot grant itself a fresh launch.
func ArmSessionRecovery(ctx context.Context, target layout.Layout, operation string) error {
	if target.Mode != layout.ModeInstalled || !change.ValidID(operation) {
		return change.ErrInvalid
	}
	return writeSessionRecovery(ctx, target, sessionRecoveryPermit{
		OperationID: operation, Directory: target.ExecutableDirectory,
	})
}

// admitSessionRecovery runs under the same gate as ArmSessionRecovery. Both an
// ordinary daemon start and the designated recovery start consume permission:
// even after that daemon exits, the receipt cannot start another generation.
func admitSessionRecovery(ctx context.Context, target layout.Layout, operation string) error {
	permit, err := readSessionRecovery(ctx, target)
	if err != nil {
		return err
	}
	if operation != "" && !permit.matches(target, operation) {
		return ErrSessionRecoverySuperseded
	}
	if permit.OperationID != "" {
		// Record revocation before serving. A durable tombstone also prevents
		// replay if this process exits without leaving its runtime record.
		return writeSessionRecovery(ctx, target, sessionRecoveryPermit{})
	}
	return nil
}

// CheckSessionRecovery avoids starting an update-specific GUI when the grant
// already expired. Daemon admission still consumes it under the startup gate.
func CheckSessionRecovery(ctx context.Context, target layout.Layout, operation string) error {
	permit, err := readSessionRecovery(ctx, target)
	if err != nil {
		return err
	}
	if !permit.matches(target, operation) {
		return ErrSessionRecoverySuperseded
	}
	return nil
}

func (permit sessionRecoveryPermit) matches(target layout.Layout, operation string) bool {
	return change.ValidID(operation) && permit.OperationID == operation &&
		strings.EqualFold(permit.Directory, target.ExecutableDirectory)
}

func readSessionRecovery(ctx context.Context, target layout.Layout) (sessionRecoveryPermit, error) {
	if target.Mode != layout.ModeInstalled {
		return sessionRecoveryPermit{}, nil
	}
	path, err := layout.MaintenanceRecord(target.SessionRecoveryPath(), target.PreviousSessionRecoveryPath())
	if err != nil {
		return sessionRecoveryPermit{}, err
	}
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return sessionRecoveryPermit{}, nil
		}
		return sessionRecoveryPermit{}, err
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return sessionRecoveryPermit{}, err
	}
	data, exists, err := store.Read(ctx, path, sessionRecoveryLimit)
	if err != nil || !exists {
		return sessionRecoveryPermit{}, err
	}
	var permit sessionRecoveryPermit
	if err := jsondoc.DecodeStrict(data, &permit); err != nil {
		return sessionRecoveryPermit{}, err
	}
	return permit, nil
}

func writeSessionRecovery(ctx context.Context, target layout.Layout, permit sessionRecoveryPermit) error {
	path, err := layout.MaintenanceRecord(target.SessionRecoveryPath(), target.PreviousSessionRecoveryPath())
	if err != nil {
		return err
	}
	return storeSessionRecovery(ctx, path, permit)
}
func storeSessionRecovery(ctx context.Context, path string, permit sessionRecoveryPermit) error {
	body, err := json.Marshal(permit)
	if err != nil {
		return err
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return err
	}
	confirmed, err := store.ReplaceSensitiveConfirmed(ctx, path, body, sessionRecoveryLimit, false)
	if err == nil && !confirmed {
		return errors.New("cannot confirm the update launch permission")
	}
	return err
}
