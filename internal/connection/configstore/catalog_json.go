package configstore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"

	binding "sidravia/internal/connection/binding"
	connectionconfig "sidravia/internal/connection/config"
	"sidravia/internal/connection/configstore/credentialstore"
	profilevalue "sidravia/internal/connection/profile"
	persistence "sidravia/internal/document"
	"sidravia/internal/document/jsondoc"
	"sidravia/internal/document/securefile"
)

const catalogSchemaVersion uint64 = 7
const ordinaryCatalogSchemaVersion uint64 = 6
const credentialCatalogSchemaVersion uint64 = 5
const catalogSchemaVersion4 uint64 = 4
const catalogSchemaVersion3 uint64 = 3
const catalogSchemaVersion2 uint64 = 2

type catalogDocumentEnvelope struct {
	OrdinaryAutomation json.RawMessage      `json:"ordinaryAutomation"`
	SchemaVersion      *uint64              `json:"schemaVersion"`
	Configurations     *[]json.RawMessage   `json:"configurations"`
	CredentialCleanup  *[]credentialCleanup `json:"credentialCleanup"`
}
type persistentNetworkBindingPolicy struct {
	Mode             *binding.Mode `json:"mode"`
	InterfaceID      *string       `json:"interfaceId"`
	LocalIPv4Address *string       `json:"localIpv4Address"`
}
type persistentNetworkBindingPolicyOutput struct {
	Mode             binding.Mode `json:"mode"`
	InterfaceID      string       `json:"interfaceId,omitempty"`
	LocalIPv4Address string       `json:"localIpv4Address,omitempty"`
}
type persistentConfiguration struct {
	ConfigurationID         *connectionconfig.ID `json:"configurationId"`
	DisplayName             *string              `json:"displayName"`
	InstitutionProfileID    *profilevalue.ID     `json:"institutionProfileId"`
	Username                *string              `json:"username"`
	Password                json.RawMessage      `json:"password"`
	CredentialReference     json.RawMessage      `json:"credentialReference"`
	NetworkBindingPolicy    json.RawMessage      `json:"networkBindingPolicy"`
	ProtocolContextOverride json.RawMessage      `json:"protocolContextOverride"`
	AutoLogin               *bool                `json:"autoLogin"`
	AutoReconnect           *bool                `json:"autoReconnect"`
}
type persistentConfigurationOutput struct {
	ConfigurationID         connectionconfig.ID                  `json:"configurationId"`
	DisplayName             string                               `json:"displayName"`
	InstitutionProfileID    profilevalue.ID                      `json:"institutionProfileId"`
	Username                string                               `json:"username"`
	Password                *string                              `json:"password,omitempty"`
	CredentialReference     credentialstore.Reference            `json:"credentialReference,omitempty"`
	NetworkBindingPolicy    persistentNetworkBindingPolicyOutput `json:"networkBindingPolicy"`
	ProtocolContextOverride json.RawMessage                      `json:"protocolContextOverride"`
	AutoLogin               bool                                 `json:"autoLogin"`
	AutoReconnect           bool                                 `json:"autoReconnect"`
}
type catalogDocumentOutput struct {
	OrdinaryAutomation *OrdinaryAutomation             `json:"ordinaryAutomation,omitempty"`
	SchemaVersion      uint64                          `json:"schemaVersion"`
	Configurations     []persistentConfigurationOutput `json:"configurations"`
	CredentialCleanup  []credentialCleanup             `json:"credentialCleanup"`
}

func (entry *credentialCleanup) UnmarshalJSON(data []byte) error {
	var wire struct {
		Scope          json.RawMessage           `json:"portableScope"`
		Reference      credentialstore.Reference `json:"reference"`
		WriteUncertain json.RawMessage           `json:"writeUncertain"`
	}
	if err := decodeCatalogObject(data, &wire, []string{"reference", "writeUncertain", "portableScope"}); err != nil {
		return err
	}
	if !wire.Reference.Valid() {
		return persistence.NewFailure(persistence.FailureInvalidDocument, nil)
	}
	var scope credentialstore.Reference
	if len(wire.Scope) != 0 && (json.Unmarshal(wire.Scope, &scope) != nil || !scope.Valid()) {
		return persistence.NewFailure(persistence.FailureInvalidDocument, nil)
	}
	var uncertain *bool
	if len(wire.WriteUncertain) > 0 {
		if err := json.Unmarshal(wire.WriteUncertain, &uncertain); err != nil || uncertain == nil {
			return persistence.NewFailure(persistence.FailureInvalidDocument, nil)
		}
	}
	*entry = credentialCleanup{Scope: string(scope), Reference: wire.Reference, WriteUncertain: uncertain != nil && *uncertain}
	return nil
}

func validCredentialReferences(records map[connectionconfig.ID]catalogRecord, cleanup []credentialCleanup) bool {
	seen := make(map[credentialstore.Reference]bool, len(records)+len(cleanup))
	for _, record := range records {
		if record.reference == "" {
			continue
		}
		if !record.reference.Valid() || record.password != "" || seen[record.reference] {
			return false
		}
		seen[record.reference] = true
	}
	for _, pending := range cleanup {
		if !pending.Reference.Valid() || seen[pending.Reference] {
			return false
		}
		seen[pending.Reference] = true
	}
	return true
}

// catalogContents is the current model independent of the input schema.
// The reader distinguishes absent fields from explicit false and preserves
// opaque protocol overrides. The writer emits only the current shape.
type catalogContents struct {
	records  map[connectionconfig.ID]catalogRecord
	cleanup  []credentialCleanup
	ordinary *OrdinaryAutomation
}

func catalogFile(withCredentials bool) securefile.JSON[catalogContents] {
	return securefile.JSON[catalogContents]{
		Limit: catalogFileSizeLimit, Version: catalogSchemaVersion,
		Unmarshal: func(data []byte) (catalogContents, error) {
			records, cleanup, ordinary, err := decodeCatalog(data, withCredentials)
			return catalogContents{records, cleanup, ordinary}, err
		},
		Marshal: func(value catalogContents) ([]byte, error) {
			return encodeCatalogDocument(value.records, value.cleanup, value.ordinary)
		},
	}
}

func decodeCatalog(data []byte, withCredentials bool) (map[connectionconfig.ID]catalogRecord, []credentialCleanup, *OrdinaryAutomation, error) {
	document, err := decodeCatalogEnvelope(data, withCredentials)
	if err != nil {
		return nil, nil, nil, err
	}
	records, err := decodeCatalogConfigurations(*document.Configurations, *document.SchemaVersion, withCredentials)
	if err != nil {
		return nil, nil, nil, err
	}
	ordinary, err := decodeOrdinaryAutomation(document.OrdinaryAutomation, records)
	if err != nil {
		return nil, nil, nil, err
	}
	var cleanup []credentialCleanup
	if withCredentials {
		cleanup = *document.CredentialCleanup
		if !validCredentialReferences(records, cleanup) {
			return nil, nil, nil, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
		}
	}
	return records, cleanup, ordinary, nil
}

func decodeCatalogEnvelope(data []byte, withCredentials bool) (catalogDocumentEnvelope, error) {
	var empty catalogDocumentEnvelope
	var preliminary struct {
		Configurations []json.RawMessage `json:"configurations"`
		Cleanup        json.RawMessage   `json:"credentialCleanup"`
	}
	if err := json.Unmarshal(data, &preliminary); err != nil {
		return empty, persistence.NewFailure(persistence.FailureInvalidDocument, err)
	}
	pointers := make([]string, len(preliminary.Configurations))
	for i := range pointers {
		pointers[i] = fmt.Sprintf("/configurations/%d/protocolContextOverride", i)
	}
	allowed := []string{"schemaVersion", "configurations", "ordinaryAutomation", "credentialCleanup"}
	var document catalogDocumentEnvelope
	if err := decodeCatalogObject(data, &document, allowed, pointers...); err != nil {
		return empty, err
	}
	if document.SchemaVersion == nil || document.Configurations == nil {
		return empty, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
	}
	version := *document.SchemaVersion
	switch version {
	case catalogSchemaVersion:
		// Version 7 has one shape. An absent ordinary policy inherits
		// per-configuration flags; an explicit policy takes precedence.
		if document.CredentialCleanup == nil || (!withCredentials && len(*document.CredentialCleanup) != 0) {
			return empty, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
		}
	case credentialCatalogSchemaVersion:
		if !withCredentials {
			return empty, persistence.NewFailure(persistence.FailureUnsupportedSchemaVersion, nil)
		}
		if document.CredentialCleanup == nil || len(document.OrdinaryAutomation) != 0 {
			return empty, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
		}
	case catalogSchemaVersion2, catalogSchemaVersion3, catalogSchemaVersion4, ordinaryCatalogSchemaVersion:
		if withCredentials {
			return empty, persistence.NewFailure(persistence.FailureUnsupportedSchemaVersion, nil)
		}
		if preliminary.Cleanup != nil || (version == ordinaryCatalogSchemaVersion) != (len(document.OrdinaryAutomation) != 0) {
			return empty, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
		}
	default:
		return empty, persistence.NewFailure(persistence.FailureUnsupportedSchemaVersion, nil)
	}
	return document, nil
}

func decodeCatalogConfigurations(rawConfigurations []json.RawMessage, schemaVersion uint64, withCredentials bool) (map[connectionconfig.ID]catalogRecord, error) {
	result := make(map[connectionconfig.ID]catalogRecord, len(rawConfigurations))
	allowed := []string{"configurationId", "displayName", "institutionProfileId", "username", "password", "networkBindingPolicy", "protocolContextOverride"}
	if schemaVersion != catalogSchemaVersion2 {
		allowed = append(allowed, "autoLogin", "autoReconnect")
	}
	if withCredentials {
		allowed = append(allowed, "credentialReference")
	}
	for _, raw := range rawConfigurations {
		var in persistentConfiguration
		if err := decodeCatalogObject(raw, &in, allowed, "/protocolContextOverride"); err != nil {
			return nil, err
		}
		if in.ConfigurationID == nil || in.DisplayName == nil || in.InstitutionProfileID == nil || in.Username == nil || len(in.NetworkBindingPolicy) == 0 || len(in.ProtocolContextOverride) == 0 {
			return nil, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
		}
		var autoLogin, autoReconnect bool
		if schemaVersion == catalogSchemaVersion2 {
			autoLogin = false
			autoReconnect = true
		} else {
			if in.AutoLogin == nil || in.AutoReconnect == nil {
				return nil, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
			}
			autoLogin = *in.AutoLogin
			autoReconnect = *in.AutoReconnect
		}
		var storedBinding persistentNetworkBindingPolicy
		if err := decodeCatalogObject(in.NetworkBindingPolicy, &storedBinding, []string{"mode", "interfaceId", "localIpv4Address"}); err != nil || storedBinding.Mode == nil {
			return nil, persistence.NewFailure(persistence.FailureInvalidDocument, err)
		}
		policy := binding.Policy{Mode: *storedBinding.Mode}
		var policyFields map[string]json.RawMessage
		if err := json.Unmarshal(in.NetworkBindingPolicy, &policyFields); err != nil {
			return nil, persistence.NewFailure(persistence.FailureInvalidDocument, err)
		}
		switch policy.Mode {
		case binding.AutomaticallySelectLatestAvailable:
			if len(policyFields) != 1 {
				return nil, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
			}
		case binding.ExplicitInterfaceAndLocalIPv4:
			if schemaVersion < catalogSchemaVersion4 || len(policyFields) != 3 || storedBinding.InterfaceID == nil || storedBinding.LocalIPv4Address == nil {
				return nil, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
			}
			address, err := netip.ParseAddr(*storedBinding.LocalIPv4Address)
			if err != nil || address.String() != *storedBinding.LocalIPv4Address {
				return nil, persistence.NewFailure(persistence.FailureInvalidDocument, err)
			}
			policy.InterfaceID = *storedBinding.InterfaceID
			policy.LocalIPv4Address = address
		default:
			return nil, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
		}
		if err := jsondoc.ValidateOpaqueObjectOrNull(in.ProtocolContextOverride); err != nil {
			return nil, err
		}
		override := profilevalue.ProtocolOverride(nil)
		if !bytes.Equal(bytes.TrimSpace(in.ProtocolContextOverride), []byte("null")) {
			override = append(override, in.ProtocolContextOverride...)
		}
		// Both pre-0.8 JLU selections upgrade to 5.2.1. An explicit
		// versioned selection must survive subsequent loads unchanged.
		profileID := *in.InstitutionProfileID
		if profileID == "jlu" && len(override) != 0 {
			// The fixed login padding has no representation in 5.2.1.
			// Leave malformed overrides intact for normal protocol validation.
			var fields map[string]json.RawMessage
			if err := jsondoc.DecodeStrict(override, &fields); err == nil && fields["loginAuthExtensionPaddingHex"] != nil {
				delete(fields, "loginAuthExtensionPaddingHex")
				override, err = json.Marshal(fields)
				if err != nil {
					return nil, persistence.NewFailure(persistence.FailureInvalidDocument, err)
				}
			}
		}
		if profileID == "jlu" || profileID == "jlu-experimental" {
			profileID = "jlu-521d"
		}
		value := connectionconfig.Configuration{ConfigurationID: *in.ConfigurationID, DisplayName: *in.DisplayName, InstitutionProfileID: profileID, Username: *in.Username, NetworkBindingPolicy: policy, ProtocolContextOverride: override, AutoLogin: autoLogin, AutoReconnect: autoReconnect}
		if err := value.Validate(); err != nil {
			return nil, persistence.NewFailure(persistence.FailureInvalidDocument, err)
		}
		if _, exists := result[value.ConfigurationID]; exists {
			return nil, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
		}
		record := catalogRecord{configuration: value}
		switch {
		case len(in.Password) != 0 && len(in.CredentialReference) == 0:
			var password *string
			if err := json.Unmarshal(in.Password, &password); err != nil || password == nil {
				return nil, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
			}
			record.password = *password
		case len(in.Password) == 0 && len(in.CredentialReference) != 0:
			if err := json.Unmarshal(in.CredentialReference, &record.reference); err != nil || !record.reference.Valid() {
				return nil, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
			}
		default:
			return nil, persistence.NewFailure(persistence.FailureInvalidDocument, nil)
		}
		result[value.ConfigurationID] = record
	}
	return result, nil
}

func encodeCatalogDocument(records map[connectionconfig.ID]catalogRecord, cleanup []credentialCleanup, ordinary *OrdinaryAutomation) ([]byte, error) {
	if !validCredentialReferences(records, cleanup) {
		return nil, persistence.NewFailure(persistence.FailureInvalidArgument, nil)
	}
	configurations, err := encodeCatalogConfigurations(records)
	if err != nil {
		return nil, err
	}
	if cleanup == nil {
		cleanup = []credentialCleanup{}
	}
	return jsondoc.MarshalDeterministic(catalogDocumentOutput{
		SchemaVersion: catalogSchemaVersion, Configurations: configurations,
		OrdinaryAutomation: ordinary, CredentialCleanup: cleanup,
	})
}

func encodeCatalogConfigurations(records map[connectionconfig.ID]catalogRecord) ([]persistentConfigurationOutput, error) {
	ids := sortedConfigurationIDs(records)
	out := make([]persistentConfigurationOutput, 0, len(ids))
	for _, id := range ids {
		record := records[id]
		if record.configuration.ConfigurationID != id || record.configuration.Validate() != nil {
			return nil, persistence.NewFailure(persistence.FailureInvalidArgument, nil)
		}
		override := json.RawMessage("null")
		if len(record.configuration.ProtocolContextOverride) > 0 {
			override = append(json.RawMessage(nil), record.configuration.ProtocolContextOverride...)
		}
		var password *string
		if record.reference == "" {
			password = &record.password
		}
		out = append(out, persistentConfigurationOutput{ConfigurationID: id, DisplayName: record.configuration.DisplayName, InstitutionProfileID: record.configuration.InstitutionProfileID, Username: record.configuration.Username, Password: password, CredentialReference: record.reference, NetworkBindingPolicy: persistentPolicyOutput(record.configuration.NetworkBindingPolicy), ProtocolContextOverride: override, AutoLogin: record.configuration.AutoLogin, AutoReconnect: record.configuration.AutoReconnect})
	}
	return out, nil
}

func persistentPolicyOutput(policy binding.Policy) persistentNetworkBindingPolicyOutput {
	out := persistentNetworkBindingPolicyOutput{Mode: policy.Mode}
	if policy.Mode == binding.ExplicitInterfaceAndLocalIPv4 {
		out.InterfaceID = policy.InterfaceID
		out.LocalIPv4Address = policy.LocalIPv4Address.String()
	}
	return out
}

// decodeCatalogObject owns exact catalog wire names. Opaque protocol fields are
// not interpreted here; their existing duplicate/value policy remains separate.
func decodeCatalogObject(data []byte, destination any, allowed []string, opaque ...string) error {
	if e := jsondoc.DecodeStrict(data, destination, opaque...); e != nil {
		return e
	}
	var fields map[string]json.RawMessage
	if e := json.Unmarshal(data, &fields); e != nil || fields == nil {
		return persistence.NewFailure(persistence.FailureInvalidDocument, nil)
	}
	for name := range fields {
		if !slices.Contains(allowed, name) {
			return persistence.NewFailure(persistence.FailureInvalidDocument, nil)
		}
	}
	return nil
}
