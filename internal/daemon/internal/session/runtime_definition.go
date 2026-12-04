package session

import (
	"errors"
	"fmt"

	"sidravia/internal/connection/auth/protocol"
	credential "sidravia/internal/connection/credential"
	environment "sidravia/internal/connection/environment"
	profilevalue "sidravia/internal/connection/profile"
)

type RuntimeDefinition struct {
	Configuration                 Configuration
	AuthenticationCredential      credential.AuthenticationCredential
	InstitutionProfile            profilevalue.Profile
	AuthenticationProtocolFactory protocol.AuthenticationProtocolFactory
	SystemHostInformation         environment.SystemHostInformation
	AutoReconnect                 bool
	// OrdinaryAutoReconnect reads the current daemon policy without blocking the actor.
	OrdinaryAutoReconnect func() bool
}

func (definition RuntimeDefinition) automaticReconnectEnabled() bool {
	if definition.OrdinaryAutoReconnect != nil {
		return definition.OrdinaryAutoReconnect()
	}
	return definition.AutoReconnect
}

func (definition RuntimeDefinition) Validate() error {
	if definition.Configuration.AuthenticationSessionID == "" {
		return fmt.Errorf("authentication session ID is required")
	}
	if definition.Configuration.InstitutionProfileID == "" {
		return fmt.Errorf("institution profile ID is required")
	}
	if err := definition.Configuration.NetworkBindingPolicy.Validate(); err != nil {
		return err
	}
	if definition.InstitutionProfile.InstitutionProfileID == "" {
		return fmt.Errorf("institution profile ID is required")
	}
	if definition.InstitutionProfile.InstitutionProfileID != definition.Configuration.InstitutionProfileID {
		return fmt.Errorf("institution profile ID does not match configuration")
	}
	if definition.InstitutionProfile.AuthenticationProtocolID == "" {
		return fmt.Errorf("authentication protocol ID is required")
	}
	if definition.AuthenticationProtocolFactory == nil {
		return fmt.Errorf("authentication protocol factory is required")
	}
	if definition.AuthenticationProtocolFactory.ProtocolID() == "" {
		return fmt.Errorf("authentication protocol factory ID is required")
	}
	if definition.InstitutionProfile.AuthenticationProtocolID != definition.AuthenticationProtocolFactory.ProtocolID() {
		return fmt.Errorf("authentication protocol ID does not match factory")
	}
	if err := definition.AuthenticationProtocolFactory.ValidateInstitutionProtocolConfiguration(
		definition.InstitutionProfile.InstitutionProtocolConfiguration,
	); err != nil {
		return errors.New("institution protocol configuration is invalid")
	}
	if err := definition.AuthenticationProtocolFactory.ValidateProtocolContextOverride(
		definition.Configuration.ProtocolContextOverride,
	); err != nil {
		return errors.New("protocol context override is invalid")
	}
	return nil
}

// AccountName returns the complete authentication username. CLI and daemon
// share one build/version, so the public Snapshot carries the full account
// name instead of a masked label; Password remains absent.
// Control-character sanitization happens at the CLI presentation boundary.
func (definition RuntimeDefinition) AccountName() string {
	return definition.AuthenticationCredential.Username
}

func (definition RuntimeDefinition) Clone() RuntimeDefinition {
	cloned := definition
	cloned.Configuration.ProtocolContextOverride = append(
		profilevalue.ProtocolOverride(nil),
		definition.Configuration.ProtocolContextOverride...,
	)
	cloned.InstitutionProfile.InstitutionProtocolConfiguration = append(
		profilevalue.ProtocolConfiguration(nil),
		definition.InstitutionProfile.InstitutionProtocolConfiguration...,
	)
	return cloned
}
