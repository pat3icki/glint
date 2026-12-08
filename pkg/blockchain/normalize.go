// SPDX-License-Identifier: MIT

package blockchain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// normalizeParams converts caller params into the canonical form handed to
// both the schema validator and Plugin.EncodeCaller: a []any or
// map[string]any whose leaves are JSON-native (see IsJSONNative).
//
//   - nil, empty input and JSON null become []any{} (a zero-argument call).
//   - json.RawMessage and []byte are treated as raw JSON and decoded exactly
//     once with UseNumber, so uint256 values are never rounded through float64.
//   - []any and map[string]any that are already JSON-native pass through
//     untouched, with no marshal or unmarshal.
//   - anything else (structs, *big.Int, common.Address, ...) takes a single
//     marshal and decode.
func normalizeParams(params any) (any, error) {
	switch v := params.(type) {
	case nil:
		return []any{}, nil
	case json.RawMessage:
		return decodeJSONNumber(v)
	case []byte:
		return decodeJSONNumber(v)
	case []any, map[string]any:
		if IsJSONNative(v) {
			return v, nil
		}
	}
	b, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("%w: params: %w", ErrInvalidCallArgs, err)
	}
	return decodeJSONNumber(b)
}

func decodeJSONNumber(b []byte) (any, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return []any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("%w: params json: %w", ErrInvalidCallArgs, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("%w: params json: unexpected trailing data", ErrInvalidCallArgs)
	}
	if out == nil { // JSON null
		return []any{}, nil
	}
	return out, nil
}

// IsJSONNative reports whether v is built only from nil, bool, string,
// json.Number, float64, Go integer kinds, []any and map[string]any. Values of
// that shape can be validated against a JSON Schema and encoded by plugins
// without a JSON round trip. Types such as *big.Int, common.Address and []byte
// are not JSON-native: they must be marshalled first.
//
// Plugins may use this to decide whether a params value is already in the
// canonical form Registry.Call produces.
func IsJSONNative(v any) bool {
	switch x := v.(type) {
	case nil, bool, string, json.Number, float64,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64:
		return true
	case []any:
		for _, e := range x {
			if !IsJSONNative(e) {
				return false
			}
		}
		return true
	case map[string]any:
		for _, e := range x {
			if !IsJSONNative(e) {
				return false
			}
		}
		return true
	}
	return false
}
