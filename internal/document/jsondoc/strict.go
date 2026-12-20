package jsondoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"sidravia/internal/document"
)

func ReadLimited(reader io.Reader, maximum int64) ([]byte, error) {
	if maximum <= 0 {
		return nil, document.NewFailure(document.FailureInvalidArgument, nil)
	}
	data, err := io.ReadAll(io.LimitReader(reader, maximum+1))
	if err != nil {
		return nil, document.NewFailure(document.FailureInvalidDocument, err)
	}
	if int64(len(data)) > maximum {
		return nil, document.NewFailure(document.FailureSizeLimitExceeded, nil)
	}
	return data, nil
}

func DecodeStrict(data []byte, destination any, opaqueJSONPointers ...string) error {
	if err := scanExactlyOne(data, opaqueJSONPointers); err != nil {
		return invalidDocument(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return invalidDocument(err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return invalidDocument(fmt.Errorf("multiple JSON values"))
		}
		return invalidDocument(err)
	}
	return nil
}

func RequireObjectFields(data []byte, fieldNames ...string) error {
	if err := scanExactlyOne(data, nil); err != nil {
		return invalidDocument(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return invalidDocument(err)
	}
	for _, fieldName := range fieldNames {
		if _, exists := fields[fieldName]; !exists {
			return invalidDocument(fmt.Errorf("required field missing"))
		}
	}
	return nil
}

func RequireSchemaVersion(data []byte, wanted uint64) error {
	if err := scanExactlyOne(data, nil); err != nil {
		return invalidDocument(err)
	}
	actual, err := SchemaVersion(data)
	if err != nil {
		return err
	}
	if actual != wanted {
		return document.NewFailure(document.FailureUnsupportedSchemaVersion, nil)
	}
	return nil
}

// SchemaVersion reads only the format discriminator. Callers must still
// strictly decode the document, including any format-specific opaque fields.
func SchemaVersion(data []byte) (uint64, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return 0, invalidDocument(err)
	}
	for name := range fields {
		if name != "schemaVersion" && strings.EqualFold(name, "schemaVersion") {
			return 0, invalidDocument(fmt.Errorf("noncanonical schemaVersion"))
		}
	}
	rawVersion, exists := fields["schemaVersion"]
	if !exists || bytes.Equal(bytes.TrimSpace(rawVersion), []byte("null")) {
		return 0, invalidDocument(fmt.Errorf("schemaVersion missing or null"))
	}
	var actual uint64
	if err := json.Unmarshal(rawVersion, &actual); err != nil {
		return 0, invalidDocument(err)
	}
	return actual, nil
}

func ValidateOpaqueObjectOrNull(data json.RawMessage) error {
	if err := validateJSONUnicode(data); err != nil {
		return invalidDocument(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return invalidDocument(err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return invalidDocument(fmt.Errorf("multiple JSON values"))
		}
		return invalidDocument(err)
	}
	if value == nil {
		return nil
	}
	if _, isObject := value.(map[string]any); !isObject {
		return invalidDocument(fmt.Errorf("opaque value is not object or null"))
	}
	return nil
}

func MarshalDeterministic(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, invalidDocument(err)
	}
	if err := scanExactlyOne(data, nil); err != nil {
		return nil, invalidDocument(err)
	}
	return data, nil
}

func invalidDocument(cause error) error {
	return document.NewFailure(document.FailureInvalidDocument, cause)
}

// ValidateValue verifies that data contains one JSON value and valid Unicode.
// Its caller supplies the operation-specific failure classification.
func ValidateValue(data []byte) error {
	if err := validateJSONUnicode(data); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := scanOpaqueValue(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("multiple JSON values")
		}
		return err
	}
	return nil
}

func scanExactlyOne(data []byte, opaqueJSONPointers []string) error {
	if err := validateJSONUnicode(data); err != nil {
		return err
	}
	skipped := make(map[string]struct{}, len(opaqueJSONPointers))
	for _, pointer := range opaqueJSONPointers {
		skipped[pointer] = struct{}{}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := scanOwnedValue(decoder, "", skipped); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return fmt.Errorf("multiple JSON values")
		}
		return err
	}
	return nil
}

func scanOwnedValue(decoder *json.Decoder, pointer string, skipped map[string]struct{}) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch token := token.(type) {
	case json.Delim:
		switch token {
		case '{':
			return scanOwnedObject(decoder, pointer, skipped)
		case '[':
			return scanOwnedArray(decoder, pointer, skipped)
		default:
			return fmt.Errorf("unexpected JSON delimiter")
		}
	default:
		return nil
	}
}

func scanOwnedObject(decoder *json.Decoder, pointer string, skipped map[string]struct{}) error {
	seen := make(map[string]struct{})
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return fmt.Errorf("object key is not a string")
		}
		if _, exists := seen[key]; exists {
			return fmt.Errorf("duplicate object key")
		}
		seen[key] = struct{}{}
		childPointer := pointer + "/" + escapeJSONPointerToken(key)
		if _, opaque := skipped[childPointer]; opaque {
			if err := scanOpaqueValue(decoder); err != nil {
				return err
			}
			continue
		}
		if err := scanOwnedValue(decoder, childPointer, skipped); err != nil {
			return err
		}
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token != json.Delim('}') {
		return fmt.Errorf("object not terminated")
	}
	return nil
}

func scanOwnedArray(decoder *json.Decoder, pointer string, skipped map[string]struct{}) error {
	for index := 0; decoder.More(); index++ {
		childPointer := pointer + "/" + strconv.Itoa(index)
		if _, opaque := skipped[childPointer]; opaque {
			if err := scanOpaqueValue(decoder); err != nil {
				return err
			}
			continue
		}
		if err := scanOwnedValue(decoder, childPointer, skipped); err != nil {
			return err
		}
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token != json.Delim(']') {
		return fmt.Errorf("array not terminated")
	}
	return nil
}

func scanOpaqueValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		return nil
	}
	switch delimiter {
	case '{', '[':
		for decoder.More() {
			if delimiter == '{' {
				if _, err := decoder.Token(); err != nil {
					return err
				}
			}
			if err := scanOpaqueValue(decoder); err != nil {
				return err
			}
		}
		closing, err := decoder.Token()
		if err != nil {
			return err
		}
		if (delimiter == '{' && closing != json.Delim('}')) || (delimiter == '[' && closing != json.Delim(']')) {
			return fmt.Errorf("opaque value not terminated")
		}
		return nil
	default:
		return fmt.Errorf("unexpected JSON delimiter")
	}
}

func escapeJSONPointerToken(token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	return strings.ReplaceAll(token, "/", "~1")
}

// validateJSONUnicode rejects replacement of malformed source strings. The JSON
// decoder still owns syntax; opaque objects keep their original field semantics.
func validateJSONUnicode(data []byte) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("invalid UTF-8")
	}
	invalid := fmt.Errorf("invalid Unicode escape")
	unit := func(offset int) (uint16, bool) {
		if offset+4 > len(data) {
			return 0, false
		}
		v, e := strconv.ParseUint(string(data[offset:offset+4]), 16, 16)
		return uint16(v), e == nil
	}
	inString := false
	for i := 0; i < len(data); i++ {
		if data[i] == '"' {
			inString = !inString
			continue
		}
		if !inString || data[i] != '\\' {
			continue
		}
		if i+1 >= len(data) {
			continue
		}
		if data[i+1] != 'u' {
			i++
			continue
		}
		high, ok := unit(i + 2)
		if !ok {
			return invalid
		}
		switch {
		case high >= 0xd800 && high <= 0xdbff:
			if i+12 > len(data) || data[i+6] != '\\' || data[i+7] != 'u' {
				return invalid
			}
			low, ok := unit(i + 8)
			if !ok || low < 0xdc00 || low > 0xdfff {
				return invalid
			}
			i += 11
		case high >= 0xdc00 && high <= 0xdfff:
			return invalid
		default:
			i += 5
		}
	}
	return nil
}
