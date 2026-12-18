package maintenance

import (
	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/ipc/contract"
)

type Intent struct {
	Mode               string               `json:"mode"` // none, desktop, headless
	Visible            bool                 `json:"visible"`
	Maintain           bool                 `json:"maintain"`
	ConfigurationID    string               `json:"configurationId,omitempty"`
	SessionMode        contract.SessionMode `json:"sessionMode,omitempty"`
	ConfigurationIDs   []string             `json:"configurationIds,omitempty"`
	InterruptedOneShot int                  `json:"interruptedOneShot,omitempty"`
}

type View struct {
	SchemaVersion int    `json:"schemaVersion"`
	OperationID   string `json:"operationId,omitempty"`
	Phase         string `json:"phase"`
	Interactive   bool   `json:"interactive"`
	Intent        Intent `json:"intent"`
}

// Configurations accepts the legacy single-configuration form and the
// advanced configuration set. An empty advanced daemon still declares its mode.
func (intent Intent) Configurations() ([]string, bool) {
	if intent.InterruptedOneShot < 0 {
		return nil, false
	}
	if intent.SessionMode == contract.SessionMulti {
		ok := intent.Mode == "headless" && !intent.Visible && !intent.Maintain &&
			intent.ConfigurationID == "" && ValidConfigurationIDs(intent.ConfigurationIDs)
		return intent.ConfigurationIDs, ok
	}
	if intent.SessionMode != "" || len(intent.ConfigurationIDs) != 0 ||
		intent.Maintain != (intent.ConfigurationID != "") {
		return nil, false
	}
	if !intent.Maintain {
		return nil, true
	}
	return []string{intent.ConfigurationID}, connectionconfig.ID(intent.ConfigurationID).Valid()
}

func ValidConfigurationIDs(ids []string) bool {
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if !connectionconfig.ID(id).Valid() {
			return false
		}
		if _, exists := seen[id]; exists {
			return false
		}
		seen[id] = struct{}{}
	}
	return true
}
