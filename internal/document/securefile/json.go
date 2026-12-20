package securefile

import (
	"context"
	"encoding/json"

	"sidravia/internal/document"
	"sidravia/internal/document/jsondoc"
)

// JSON describes one on-disk format. Zero Version keeps unversioned wire
// contracts intact. By default only the current schema is accepted.
type JSON[T any] struct {
	Limit   int64
	Version uint64
	// A custom decoder must strictly validate every supported input shape
	// and convert directly to T. It never receives a future version.
	Unmarshal func([]byte) (T, error)
	// Marshal must produce the current wire shape, with no trailing newline.
	Marshal func(T) ([]byte, error)
}

// Decode also reports the source version so a caller can decide when it
// is safe to commit a migration. Reading never writes a converted document.
func (f JSON[T]) Decode(data []byte) (T, uint64, error) {
	var value T
	if int64(len(data)) > f.Limit {
		return value, 0, document.NewFailure(document.FailureSizeLimitExceeded, nil)
	}
	version, err := f.schema(data)
	if err != nil {
		return value, 0, err
	}
	if f.Unmarshal != nil {
		value, err = f.Unmarshal(data)
	} else if version != f.Version {
		err = document.NewFailure(document.FailureUnsupportedSchemaVersion, nil)
	} else {
		err = jsondoc.DecodeStrict(data, &value)
	}
	if err != nil {
		var zero T
		return zero, 0, err
	}
	return value, version, nil
}

func (f JSON[T]) schema(data []byte) (uint64, error) {
	if f.Version == 0 {
		return 0, nil
	}
	version, err := jsondoc.SchemaVersion(data)
	if err != nil {
		return 0, err
	}
	if version > f.Version {
		return 0, document.NewFailure(document.FailureUnsupportedSchemaVersion, nil)
	}
	return version, nil
}

// Load reports whether the file was read. A read error returns false,
// while malformed contents return true with a decoding error.
func (f JSON[T]) Load(ctx context.Context, store Store, path string) (value T, read bool, err error) {
	data, exists, err := store.Read(ctx, path, f.Limit)
	if err != nil || !exists {
		return value, false, err
	}
	value, _, err = f.Decode(data)
	return value, true, err
}

// Encode checks the persisted size before callers create migration backups
// or commit associated resources. The store owns the trailing newline.
func (f JSON[T]) Encode(value T) ([]byte, error) {
	var data []byte
	var err error
	if f.Marshal != nil {
		data, err = f.Marshal(value)
	} else {
		data, err = json.Marshal(value)
	}
	if err != nil {
		return nil, err
	}
	if persistedSize(data) > f.Limit {
		return nil, document.NewFailure(document.FailureSizeLimitExceeded, nil)
	}
	if f.Version != 0 {
		if err := jsondoc.RequireSchemaVersion(data, f.Version); err != nil {
			return nil, err
		}
	}
	return data, nil
}

// Save is for replaceable, non-sensitive documents. Sensitive owners use
// Encode and explicitly select their required protection and confirmation.
func (f JSON[T]) Save(ctx context.Context, store Store, path string, value T) error {
	data, err := f.Encode(value)
	if err != nil {
		return err
	}
	return store.Replace(ctx, path, data)
}
