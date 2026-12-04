package driver

import (
	"context"

	"time"

	"sidravia/internal/connection/auth/internal/drcom/settings"
)

// sendKA1 builds and sends one KA1 request using the login salt and current
// Auth Info, and accepts a structurally valid KA1 response.
func (exec *execution) sendKA1(ctx context.Context, phase string) *runError {
	if exec.consumePingReply() {
		exec.experimental.pingChallenge = nil
		return nil
	}
	if exec.experimental.challengePing {
		return exec.sendChallengePing(ctx, phase)
	}
	passwordBytes, err := settings.EncodeText(exec.definition.login.password)
	if err != nil {
		return contractViolationError("ka1 build", err)
	}
	digestA := md5A(exec.salt[:], passwordBytes)
	req, err := buildOfficialPingRequest(digestA, exec.authInfo, uint16(time.Now().Unix()))

	if err != nil {
		return contractViolationError("ka1 build", err)
	}

	return exec.exchangeExperimentalPing(ctx, req, phase)
}
