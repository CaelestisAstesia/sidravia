package contract

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestConfigurationAvailabilityOwnsMetadataAndStrictGrammar(t *testing.T) {
	value := ConfigurationResult{ConfigurationID: "c", InstitutionProfileID: "i", InstitutionDisplayName: "Institution", AuthenticationProtocolID: "p", Username: "u", StorageProtection: "protected", NetworkBindingPolicy: NetworkBindingPolicy{Mode: "automatically_select_latest_available"}, RuntimeAvailability: "available"}
	for _, status := range []string{"available", "protocol_unavailable", "override_invalid", "profile_unavailable"} {
		value.RuntimeAvailability = status
		if status == "profile_unavailable" {
			value.InstitutionDisplayName = ""
			value.AuthenticationProtocolID = ""
		}
		raw, err := MarshalConfigurationResult(value)
		if err != nil {
			t.Fatal(status, err)
		}
		got, err := DecodeConfigurationResult(raw)
		if err != nil || got.RuntimeAvailability != status || got.CredentialStored {
			t.Fatal("read facts lost", err)
		}
		for _, bad := range []string{strings.Replace(string(raw), `"runtimeAvailability":`, `"unknown":`, 1), strings.Replace(string(raw), `"username":"u"`, `"username":"u","\u0075sername":"u"`, 1), strings.Replace(string(raw), `"username":"u"`, `"username":"\ud800"`, 1), strings.Replace(string(raw), `"credentialStored":false`, `"credentialStored":null`, 1), string(raw) + "{}"} {
			if _, err := DecodeConfigurationResult([]byte(bad)); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		}
		if status == "profile_unavailable" {
			value.InstitutionDisplayName = "invented"
		} else {
			value.InstitutionDisplayName = ""
		}
		if _, err := MarshalConfigurationResult(value); err == nil {
			t.Fatal("invalid conditional metadata accepted", status)
		}
		value.InstitutionDisplayName = "Institution"
	}
	value.RuntimeAvailability = "future"
	if _, err := MarshalConfigurationResult(value); err == nil {
		t.Fatal("unknown availability accepted")
	}
	if _, err := DecodeConfigurationListResult([]byte(`{"storageProtection":"protected","configurations":[]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeConfigurationListResult([]byte(`{"storageProtection":"protected","configurations":null}`)); err == nil {
		t.Fatal("null configurations accepted")
	}
}

func TestConfigurationResultEncoderMatchesStrictDecoder(t *testing.T) {
	valid := ConfigurationResult{
		RuntimeAvailability:  "available",
		NetworkBindingPolicy: NetworkBindingPolicy{Mode: "explicit_interface_and_local_ipv4", InterfaceID: "loopback", LocalIPv4Address: "127.0.0.1"},
		ConfigurationID:      "campus", DisplayName: "<测\"试>", InstitutionProfileID: "jlu",
		InstitutionDisplayName: "吉林大学", AuthenticationProtocolID: "drcom-5.2.0-d",
		Username: "user", StorageProtection: "protected",
	}
	cases := []struct {
		name   string
		change func(*ConfigurationResult)
	}{
		{"valid", func(*ConfigurationResult) {}},
		{"empty identifier", func(v *ConfigurationResult) { v.ConfigurationID = "" }},
		{"unexpected profile metadata", func(v *ConfigurationResult) { v.RuntimeAvailability = "profile_unavailable" }},
		{"missing profile metadata", func(v *ConfigurationResult) { v.InstitutionDisplayName = "" }},
		{"unknown state", func(v *ConfigurationResult) { v.RuntimeAvailability = "?" }},
		{"unknown protection", func(v *ConfigurationResult) { v.StorageProtection = "?" }},
		{"noncanonical address", func(v *ConfigurationResult) { v.NetworkBindingPolicy.LocalIPv4Address = "127.0.0.01" }},
		{"mixed binding", func(v *ConfigurationResult) { v.NetworkBindingPolicy.Mode = "automatically_select_latest_available" }},
		{"normalizes malformed bytes", func(v *ConfigurationResult) {
			v.NetworkBindingPolicy.InterfaceID = "lo\xff\xff"
			v.DisplayName = "\xff"
		}},
		{"normalization exceeds interface length", func(v *ConfigurationResult) {
			v.NetworkBindingPolicy.InterfaceID = strings.Repeat("a", 252) + "\xff\xff"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value := valid
			tc.change(&value)
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			_, decodeErr := DecodeConfigurationResult(raw)
			got, encodeErr := MarshalConfigurationResult(value)
			if !bytes.Equal(got, raw) || (decodeErr == nil) != (encodeErr == nil) {
				t.Fatalf("wire equal=%t, strict decoder=%v, encoder=%v", bytes.Equal(got, raw), decodeErr, encodeErr)
			}

			list := ConfigurationListResult{StorageProtection: "protected", Configurations: []ConfigurationResult{value}}
			assertConfigurationListEncoderMatchesDecoder(t, list)
		})
	}
	for _, list := range []ConfigurationListResult{
		{StorageProtection: "protected"},
		{StorageProtection: "protected", Configurations: []ConfigurationResult{}, NextCursor: "cursor"},
		{StorageProtection: "protected", Configurations: []ConfigurationResult{valid}, NextCursor: strings.Repeat("a", 90) + "\xff\xff"},
		{StorageProtection: "protected", Configurations: []ConfigurationResult{valid}, NextCursor: strings.Repeat("a", 91) + "\xff\xff"},
	} {
		assertConfigurationListEncoderMatchesDecoder(t, list)
	}
}

func assertConfigurationListEncoderMatchesDecoder(t *testing.T, list ConfigurationListResult) {
	t.Helper()
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	_, decodeErr := DecodeConfigurationListResult(raw)
	got, encodeErr := MarshalConfigurationListResult(list)
	if !bytes.Equal(got, raw) || (decodeErr == nil) != (encodeErr == nil) {
		t.Fatalf("list wire equal=%t, strict decoder=%v, encoder=%v", bytes.Equal(got, raw), decodeErr, encodeErr)
	}
}
