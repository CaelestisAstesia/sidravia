package configstore

import (
	"context"
	"encoding/json"

	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/document"
)

// OrdinaryAutomation is the software-level policy for ordinary sessions.
type OrdinaryAutomation struct {
	SelectedConfigurationID connectionconfig.ID `json:"selectedConfigurationId"`
	AutoLogin               bool                `json:"autoLogin"`
	AutoReconnect           bool                `json:"autoReconnect"`
}

type OrdinaryAutomationUpdate struct {
	SelectedConfigurationID *connectionconfig.ID
	ExpectedVersion         string
	AutoLogin               *bool
	AutoReconnect           *bool
}

type ordinaryAutomationState struct {
	value         OrdinaryAutomation
	explicit      bool
	loginRevision uint64
}

// OrdinaryAutomation is safe to read from a session actor, including during
// a catalog write. Only a successful catalog commit publishes a new value.
func (catalog *Catalog) OrdinaryAutomation() OrdinaryAutomation {
	return catalog.ordinary.Load().value
}

func (catalog *Catalog) AutomaticLoginTarget() (connectionconfig.ID, uint64) {
	state := catalog.ordinary.Load()
	if !state.value.AutoLogin {
		return "", state.loginRevision
	}
	return state.value.SelectedConfigurationID, state.loginRevision
}

func (catalog *Catalog) HasOrdinaryAutomation() bool {
	return catalog.ordinary.Load().explicit
}

func (catalog *Catalog) UpdateOrdinaryAutomation(ctx context.Context, update OrdinaryAutomationUpdate, allow bool) (OrdinaryAutomation, error) {
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	if err := validateCatalogContext(ctx); err != nil {
		return OrdinaryAutomation{}, err
	}
	current := catalog.ordinary.Load()
	next := current.value
	if id := update.SelectedConfigurationID; id != nil {
		record, found := catalog.records[*id]
		if !found || record.version != update.ExpectedVersion {
			return OrdinaryAutomation{}, ErrVersionConflict
		}
		next.SelectedConfigurationID = *id
	}
	if update.AutoLogin != nil {
		next.AutoLogin = *update.AutoLogin
	}
	if update.AutoReconnect != nil {
		next.AutoReconnect = *update.AutoReconnect
	}
	if current.explicit && next == current.value {
		return next, nil
	}
	if err := catalog.commitWithOrdinary(ctx, cloneRecords(catalog.records), catalog.credentialCleanup, &next, allow); err != nil {
		return OrdinaryAutomation{}, err
	}
	return next, nil
}

func legacyOrdinaryAutomation(records map[connectionconfig.ID]catalogRecord) OrdinaryAutomation {
	value := OrdinaryAutomation{AutoReconnect: true}
	var first, login connectionconfig.ID
	loginCount := 0
	for id, record := range records {
		if first == "" || id < first {
			first = id
		}
		if record.configuration.AutoLogin {
			login = id
			loginCount++
		}
	}
	value.SelectedConfigurationID = first
	if loginCount == 1 {
		value.SelectedConfigurationID = login
		value.AutoLogin = true
	}
	if selected, found := records[value.SelectedConfigurationID]; found {
		value.AutoReconnect = selected.configuration.AutoReconnect
	}
	return value
}

func decodeOrdinaryAutomation(raw json.RawMessage, records map[connectionconfig.ID]catalogRecord) (*OrdinaryAutomation, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var wire struct {
		SelectedConfigurationID *connectionconfig.ID `json:"selectedConfigurationId"`
		AutoLogin               *bool                `json:"autoLogin"`
		AutoReconnect           *bool                `json:"autoReconnect"`
	}
	if err := decodeCatalogObject(raw, &wire, []string{"selectedConfigurationId", "autoLogin", "autoReconnect"}); err != nil {
		return nil, err
	}
	if wire.SelectedConfigurationID == nil || wire.AutoLogin == nil || wire.AutoReconnect == nil {
		return nil, document.NewFailure(document.FailureInvalidDocument, nil)
	}
	id := *wire.SelectedConfigurationID
	if _, found := records[id]; id != "" && !found {
		return nil, document.NewFailure(document.FailureInvalidDocument, nil)
	}
	return &OrdinaryAutomation{SelectedConfigurationID: id, AutoLogin: *wire.AutoLogin, AutoReconnect: *wire.AutoReconnect}, nil
}
