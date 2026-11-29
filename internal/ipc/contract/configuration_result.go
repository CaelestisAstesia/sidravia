package contract

import (
	"encoding/json"
	"errors"
	"unicode/utf8"
)

func (value *ConfigurationResult) UnmarshalJSON(data []byte) error {
	if err := strictObjectFields(data, []string{"configurationId", "displayName", "institutionProfileId", "institutionDisplayName", "authenticationProtocolId", "username", "credentialStored", "storageProtection", "autoLogin", "autoReconnect", "networkBindingPolicy", "runtimeAvailability"}, "version", "overrideState", "overrideSchemaVersion", "passwordStorage"); err != nil {
		return err
	}
	type plain ConfigurationResult
	var wire plain
	if err := decodeStrict(data, &wire); err != nil {
		return err
	}
	if err := ConfigurationResult(wire).validate(); err != nil {
		return err
	}
	*value = ConfigurationResult(wire)
	return nil
}

func (value ConfigurationResult) validate() error {
	if value.ConfigurationID == "" || value.InstitutionProfileID == "" || value.Username == "" || !resultProtection(value.StorageProtection) || !validPasswordStorage(value.PasswordStorage) {
		return errors.New("invalid configuration result")
	}
	policy := value.NetworkBindingPolicy
	if !utf8.ValidString(policy.InterfaceID) {
		// encoding/json replaces each malformed byte with U+FFFD before
		// the decoder checks the interface identifier and its byte length.
		policy.InterfaceID = string([]rune(policy.InterfaceID))
	}
	if _, err := policy.Domain(); err != nil {
		return err
	}
	switch value.RuntimeAvailability {
	case "profile_unavailable":
		if value.InstitutionDisplayName != "" || value.AuthenticationProtocolID != "" {
			return errors.New("unexpected unavailable Profile metadata")
		}
	case "available", "protocol_unavailable", "override_invalid":
		if value.InstitutionDisplayName == "" || value.AuthenticationProtocolID == "" {
			return errors.New("missing known Profile metadata")
		}
	default:
		return errors.New("invalid runtime availability")
	}
	return nil
}

func resultProtection(value string) bool { return value == "protected" || value == "unprotected" }
func (value *ConfigurationListResult) UnmarshalJSON(data []byte) error {
	if err := strictObjectFields(data, []string{"storageProtection", "configurations"}, "nextCursor"); err != nil {
		return err
	}
	type plain ConfigurationListResult
	var wire plain
	if err := decodeStrict(data, &wire); err != nil {
		return err
	}
	if err := ConfigurationListResult(wire).validatePage(); err != nil {
		return err
	}
	*value = ConfigurationListResult(wire)
	return nil
}

func (value ConfigurationListResult) validatePage() error {
	cursor := value.NextCursor
	if !utf8.ValidString(cursor) {
		cursor = string([]rune(cursor))
	}
	if !resultProtection(value.StorageProtection) || value.Configurations == nil ||
		len(cursor) > 96 || cursor != "" && len(value.Configurations) == 0 {
		return errors.New("invalid configuration list")
	}
	return nil
}
func DecodeConfigurationResult(data []byte) (ConfigurationResult, error) {
	var value ConfigurationResult
	err := decodeStrict(data, &value)
	return value, err
}
func DecodeConfigurationListResult(data []byte) (ConfigurationListResult, error) {
	var value ConfigurationListResult
	err := decodeStrict(data, &value)
	return value, err
}
func MarshalConfigurationResult(value ConfigurationResult) (json.RawMessage, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	// The struct and its typed policy fix the wire shape. Only the value
	// checks from the decoder apply to JSON produced by this encoder.
	return data, value.validate()
}
func MarshalConfigurationListResult(value ConfigurationListResult) (json.RawMessage, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if err := value.validatePage(); err != nil {
		return data, err
	}
	for _, row := range value.Configurations {
		if err := row.validate(); err != nil {
			return data, err
		}
	}
	return data, nil
}
