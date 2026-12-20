// Package drcom521d describes the institution parameters supported by the DrCOM521D protocol.
package drcom521d

import (
	"fmt"
	"sidravia/internal/connection/auth/internal/drcom/settings"
	"sidravia/internal/connection/profile"
	"time"
)

// ProtocolID selects this driver in an institution profile.
const ProtocolID profile.ProtocolID = "drcom521d"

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
		return settings.Institution{}, fmt.Errorf("d521 timing exceeds bounded policy")
	}
	return cfg, nil
}
