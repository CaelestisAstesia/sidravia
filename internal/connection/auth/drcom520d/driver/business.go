package driver

import (
	"sidravia/internal/connection/auth/internal/drcom/settings"
	"sidravia/internal/connection/auth/protocol"
	profilevalue "sidravia/internal/connection/profile"
)

func (factory) BusinessCapabilities(raw profilevalue.ProtocolConfiguration) (protocol.BusinessCapabilities, error) {
	_, err := settings.DecodeInstitution(raw)
	return protocol.BusinessCapabilities{}, err
}
