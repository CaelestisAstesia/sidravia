package contract

import "fmt"

const (
	MethodOrdinaryAutomationGet    = "configuration.ordinary_automation"
	MethodOrdinaryAutomationUpdate = "configuration.set_ordinary_automation"
)

type OrdinaryAutomationUpdatePayload struct {
	SelectedConfigurationID *string `json:"selectedConfigurationId,omitempty"`
	ExpectedVersion         string  `json:"expectedVersion,omitempty"`
	AutoLogin               *bool   `json:"autoLogin,omitempty"`
	AutoReconnect           *bool   `json:"autoReconnect,omitempty"`
	AllowInsecureStorage    bool    `json:"allowInsecureStorage,omitempty"`
}

func DecodeOrdinaryAutomationUpdatePayload(data []byte) (OrdinaryAutomationUpdatePayload, error) {
	var value OrdinaryAutomationUpdatePayload
	fields := []string{"selectedConfigurationId", "expectedVersion", "autoLogin", "autoReconnect", "allowInsecureStorage"}
	if err := decodeRequestPayload(data, &value, fields...); err != nil {
		return OrdinaryAutomationUpdatePayload{}, err
	}
	if err := rejectNullFields(data, fields...); err != nil {
		return OrdinaryAutomationUpdatePayload{}, err
	}
	if (value.SelectedConfigurationID == nil) != (value.ExpectedVersion == "") ||
		value.SelectedConfigurationID == nil && value.AutoLogin == nil && value.AutoReconnect == nil {
		return OrdinaryAutomationUpdatePayload{}, fmt.Errorf("missing ordinary automation update or selection version")
	}
	return value, nil
}
