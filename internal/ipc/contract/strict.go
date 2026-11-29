package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"unicode/utf8"
)

// rejectDuplicateJSONKeys scans one complete JSON value and rejects repeated
// member names in every object, including nested objects and array elements.
// json.Decoder.Token returns decoded strings, so escaped-equivalent names are
// compared by their actual key values. The scanner intentionally does not
// include key or value bytes in its diagnostic.
func rejectDuplicateJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := scanJSONValue(decoder); err != nil {
		return err
	}
	return nil
}

func scanJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok {
				return fmt.Errorf("duplicate key scan: object member name is not a string")
			}
			if _, exists := seen[name]; exists {
				return fmt.Errorf("duplicate object key")
			}
			seen[name] = struct{}{}
			if err := scanJSONValue(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	case '[':
		for decoder.More() {
			if err := scanJSONValue(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	default:
		return fmt.Errorf("duplicate key scan: unexpected delimiter")
	}
}

// decodeStrict decodes exactly one JSON value into target while rejecting
// unknown fields, null or empty input, trailing JSON values and trailing
// garbage. Duplicate validation runs after those existing diagnostics.
func decodeStrict(data []byte, target any) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return fmt.Errorf("decode payload: missing payload")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode payload: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err == nil {
		return fmt.Errorf("decode payload: trailing data")
	} else if err != io.EOF {
		return fmt.Errorf("decode payload: trailing garbage")
	}
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return fmt.Errorf("decode payload: %w", err)
	}
	return nil
}

// requestFields checks decoded member names exactly. encoding/json otherwise
// accepts case-insensitive aliases for struct fields. Nested owned objects have
// their own decoders; opaque protocol overrides keep their case-sensitive keys.
func requestFields(data []byte, allowed ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("invalid request object")
	}
	for name := range fields {
		if !slices.Contains(allowed, name) {
			return fmt.Errorf("unknown request field")
		}
	}
	return nil
}

// decodeRequestPayload rejects Unicode replacement before decoding strings and
// only returns payloads whose member names match the owned wire contract.
func decodeRequestPayload(data []byte, target any, allowed ...string) error {
	if validateJSONUnicode(data) != nil {
		return fmt.Errorf("invalid request Unicode")
	}
	if err := decodeStrict(data, target); err != nil {
		return err
	}
	return requestFields(data, allowed...)
}

func strictObjectFields(data []byte, required []string, optional ...string) error {
	if err := validateJSONUnicode(data); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := decodeStrict(data, &fields); err != nil {
		return err
	}
	allowed := make(map[string]bool, len(required)+len(optional))
	for _, key := range required {
		raw, ok := fields[key]
		if !ok || string(raw) == "null" {
			return errors.New("invalid network result field")
		}
		allowed[key] = true
	}
	for _, key := range optional {
		allowed[key] = true
	}
	for key, raw := range fields {
		if !allowed[key] || string(raw) == "null" {
			return errors.New("invalid network result field")
		}
	}
	return nil
}

// validateJSONUnicode checks owned JSON strings before encoding/json
// can replace invalid UTF-8 or unpaired UTF-16 escapes with U+FFFD. It scans all
// strings, including nested member names; JSON syntax remains decodeStrict's
// responsibility. Escaped backslashes and quotes are skipped as single escapes.
func validateJSONUnicode(data []byte) error {
	invalid := errors.New("invalid network result Unicode")
	if !utf8.Valid(data) {
		return invalid
	}
	codeUnit := func(offset int) (uint16, bool) {
		if offset+4 > len(data) {
			return 0, false
		}
		unit, err := strconv.ParseUint(string(data[offset:offset+4]), 16, 16)
		return uint16(unit), err == nil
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
		unit, ok := codeUnit(i + 2)
		if !ok {
			return invalid
		}
		switch {
		case unit >= 0xd800 && unit <= 0xdbff:
			if i+12 > len(data) || data[i+6] != '\\' || data[i+7] != 'u' {
				return invalid
			}
			low, ok := codeUnit(i + 8)
			if !ok || low < 0xdc00 || low > 0xdfff {
				return invalid
			}
			i += 11
		case unit >= 0xdc00 && unit <= 0xdfff:
			return invalid
		default:
			i += 5
		}
	}
	return nil
}

// DecodeEmptyPayload accepts exactly one empty JSON object.
func DecodeEmptyPayload(data []byte) error {
	var payload struct{}
	if err := decodeRequestPayload(data, &payload); err != nil {
		return err
	}
	return nil
}
