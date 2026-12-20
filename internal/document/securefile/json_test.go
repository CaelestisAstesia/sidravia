package securefile

import (
	"bytes"
	"os"
	"testing"

	"sidravia/internal/document"
	"sidravia/internal/document/jsondoc"
)

type settingsFixture struct {
	Version uint64 `json:"schemaVersion"`
	Enabled bool   `json:"enabled"`
}

func TestJSONUpgradeRequiresExplicitSave(t *testing.T) {
	store, err := NewSecureStore(SecureStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, path := t.Context(), testDestination(t)
	file := JSON[settingsFixture]{Limit: 128, Version: 2}
	if _, read, err := file.Load(ctx, store, path); err != nil || read {
		t.Fatal(read, err)
	}
	old := []byte(`{"schemaVersion":1}`)
	if err := store.Replace(ctx, path, old); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, read, err := file.Load(ctx, store, path)
	if !read {
		t.Fatal("old format classified as missing")
	}
	requireFailureCode(t, err, document.FailureUnsupportedSchemaVersion)
	file.Unmarshal = func(data []byte) (settingsFixture, error) {
		// Missing enabled defaults to true. An explicit false survives.
		value := settingsFixture{Enabled: true}
		if err := jsondoc.DecodeStrict(data, &value); err != nil {
			return settingsFixture{}, err
		}
		value.Version = 2
		return value, nil
	}
	upgraded, read, err := file.Load(ctx, store, path)
	if err != nil || !read || !upgraded.Enabled || upgraded.Version != 2 {
		t.Fatal(upgraded, read, err)
	}
	explicit, version, err := file.Decode([]byte(`{"schemaVersion":1,"enabled":false}`))
	if err != nil || version != 1 || explicit.Enabled {
		t.Fatal(explicit, version, err)
	}
	requireFailureCode(t, file.Save(ctx, store, path, settingsFixture{Version: 1}), document.FailureUnsupportedSchemaVersion)
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, original) {
		t.Fatal("read or rejected write changed source")
	}
	if err := file.Save(ctx, store, path, upgraded); err != nil {
		t.Fatal(err)
	}
	file.Unmarshal = nil
	if got, ok, err := file.Load(ctx, store, path); err != nil || !ok || got != upgraded {
		t.Fatal(got, ok, err)
	}
}

func TestJSONVersionAndSizeBoundaries(t *testing.T) {
	file := JSON[settingsFixture]{Limit: 128, Version: 2}
	for _, raw := range []string{`{}`, `{"schemaVersion":null}`, `{"schemaVersion":2,"SchemaVersion":2}`, `{"schemaVersion":2,"schemaVersion":2}`, `{"schemaVersion":2,"extra":1}`} {
		_, _, err := file.Decode([]byte(raw))
		requireFailureCode(t, err, document.FailureInvalidDocument)
	}
	file.Unmarshal = func([]byte) (settingsFixture, error) {
		t.Fatal("future data passed to migration")
		return settingsFixture{}, nil
	}
	_, _, err := file.Decode([]byte(`{"schemaVersion":3}`))
	requireFailureCode(t, err, document.FailureUnsupportedSchemaVersion)
	value := settingsFixture{Version: 2}
	data, err := file.Encode(value)
	if err != nil {
		t.Fatal(err)
	}
	file.Limit = int64(len(data))
	_, err = file.Encode(value)
	requireFailureCode(t, err, document.FailureSizeLimitExceeded)
	file.Limit++
	if _, err := file.Encode(value); err != nil {
		t.Fatal(err)
	}
	file.Limit = 128
	file.Marshal = func(settingsFixture) ([]byte, error) {
		return []byte(`{"schemaVersion":1,"schemaVersion":2}`), nil
	}
	_, err = file.Encode(value)
	requireFailureCode(t, err, document.FailureInvalidDocument)
}
