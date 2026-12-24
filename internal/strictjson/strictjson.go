// Package strictjson decodes JSON that a safety check depends on.
//
// The standard decoder drops an unknown field and keeps the last of two equal keys.
// A safety check must not lose a value without an error.
//
// No error holds a value from the input.
// An error can hold the name of a struct field or the name of an unknown field.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Keys tells when two keys of one JSON object are the same key.
type Keys func(string) string

// These functions compare the keys of one object.
var (
	// Exact keeps the case. A plan can hold a map with the keys Name and name.
	Exact Keys = func(key string) string { return key }
	// Fold ignores the case, because the standard decoder ignores the case of a field name.
	Fold Keys = strings.ToLower
)

// Decode decodes the one JSON value in raw into v.
// An unknown field, a second value, and an object with the same key two times are errors.
func Decode(raw []byte, v any, keys Keys) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return errors.New("the JSON is empty")
	}
	// Unmarshal reads the whole input, limits the depth, and refuses a second value.
	var whole json.RawMessage
	if err := json.Unmarshal(raw, &whole); err != nil {
		var syntax *json.SyntaxError
		errors.As(err, &syntax)
		return fmt.Errorf("the JSON is not valid at byte %d", syntax.Offset)
	}
	if at, ok := repeated(json.NewDecoder(bytes.NewReader(raw)), keys); ok {
		return fmt.Errorf("an object has the same key two times at byte %d", at)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	var wrong *json.UnmarshalTypeError
	if errors.As(err, &wrong) && wrong.Field == "" {
		return errors.New("the JSON value has the wrong type")
	}
	if errors.As(err, &wrong) {
		return fmt.Errorf("the field %q has the wrong type", wrong.Field)
	}
	if err != nil {
		return errors.New(strings.TrimPrefix(err.Error(), "json: "))
	}
	return nil
}

// repeated reads one value and returns the position of the first repeated key.
// The input is valid JSON, so Token returns no error.
func repeated(dec *json.Decoder, keys Keys) (int64, bool) {
	tok, _ := dec.Token()
	open, ok := tok.(json.Delim)
	if !ok {
		return 0, false
	}
	seen := map[string]bool{}
	for dec.More() {
		if open == '{' {
			tok, _ := dec.Token()
			key := keys(tok.(string))
			if seen[key] {
				return dec.InputOffset(), true
			}
			seen[key] = true
		}
		if at, bad := repeated(dec, keys); bad {
			return at, true
		}
	}
	_, _ = dec.Token()
	return 0, false
}
