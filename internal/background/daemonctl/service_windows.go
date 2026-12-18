package daemonctl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"sidravia/internal/background/winservice"
	"sidravia/internal/ipc/client"
	"sidravia/internal/ipc/transport"
)

// Keep the verified handle for business calls. A status probe owns it only
// for the duration of the check and closes it before returning.
func openMachine(ctx context.Context, identity Identity) (GenerationConnection, ProbeResult, error) {
	if err := identity.validate(); err != nil {
		return GenerationConnection{}, ProbeResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, defaultDependencies().callTimeout)
	defer cancel()
	raw, peer, err := winservice.DialStream(ctx, identity.BuildID, identity.ProductVersion)
	if err != nil {
		return GenerationConnection{}, ProbeResult{}, wrapSafeOperation("连接 Windows 系统服务", err)
	}
	conn := client.NewConnected(transport.Stream(raw), identity.BuildID)
	result, err := inspectMachineStatus(ctx, conn, identity, int(peer.PID))
	if err != nil {
		return GenerationConnection{}, ProbeResult{}, wrapSafeOperation("核对 Windows 系统服务状态", errors.Join(err, conn.Close()))
	}
	digest := sha256.Sum256([]byte(peer.Generation))
	result.serviceGeneration = hex.EncodeToString(digest[:])
	return GenerationConnection{Client: conn, Generation: digest}, result, nil
}

// ServiceGenerationID binds a subsequent GUI relay to the service observed
// during bootstrap. It conveys no authorization to open the pipe.
func ServiceGenerationID(generation string) string {
	digest := sha256.Sum256([]byte(generation))
	return hex.EncodeToString(digest[:])
}

// ConfirmMachineService verifies that the authorized pipe still belongs to
// the exact running process just observed by the installation manager.
func ConfirmMachineService(ctx context.Context, identity Identity, pid uint32) error {
	if pid == 0 {
		return ErrConnectionUnavailable
	}
	result, err := probeMachineStatus(ctx, identity)
	if err != nil {
		return err
	}
	if result.Status.PID != int(pid) {
		return ErrModeConflict
	}
	return nil
}
