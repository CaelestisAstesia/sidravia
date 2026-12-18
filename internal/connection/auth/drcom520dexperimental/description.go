// Package drcom520dexperimental describes the institution parameters supported by the DrCOM520D protocol.
package drcom520dexperimental

import (
	"fmt"
	"sidravia/internal/connection/auth/internal/drcom/settings"
	"sidravia/internal/connection/profile"
	"time"
)

// ProtocolID selects this driver in an institution profile.
const ProtocolID profile.ProtocolID = "drcom520d-experimental"

// ValidateInstitution applies the exact static rules used by the runtime.
func ValidateInstitution(raw profile.ProtocolConfiguration) error {
	_, err := DecodeInstitution(raw)
	return err
}

func DecodeInstitution(raw []byte) (settings.Institution, error) {
	cfg, err := settings.DecodeModuleInstitution(raw)
	if err != nil {
		return settings.Institution{}, err
	}
	if cfg.HeartbeatInterval > time.Minute || cfg.ChallengeTimeout > 10*time.Second || cfg.LoginTimeout > 10*time.Second || cfg.KeepaliveTimeout > 10*time.Second || cfg.LogoutTimeout > 2*time.Second || cfg.BusyMaxAttempts > 3 || cfg.BusyBackoffMax > 2*time.Second {
		return settings.Institution{}, fmt.Errorf("experimental timing exceeds bounded policy")
	}
	return cfg, nil
}
