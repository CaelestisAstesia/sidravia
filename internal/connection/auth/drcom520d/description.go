// Package drcom520d describes the institution parameters supported by the DrCOM520D protocol.
package drcom520d

import (
	"sidravia/internal/connection/auth/internal/drcom/settings"
	"sidravia/internal/connection/profile"
)

// ProtocolID selects this driver in an institution profile.
const ProtocolID profile.ProtocolID = "drcom520d"

// ValidateInstitution applies the exact static rules used by the runtime.
func ValidateInstitution(raw profile.ProtocolConfiguration) error {
	_, err := settings.DecodeInstitution(raw)
	return err
}
