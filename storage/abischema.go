// SPDX-License-Identifier: MIT

package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrABISchemaNotFound is returned when no ABI schema matches the requested key.
var ErrABISchemaNotFound = errors.New("storage: abi schema not found")

// ErrFlavourNotFound is returned when a flavour lookup has no match.
var ErrFlavourNotFound = errors.New("storage: flavour not found")

// ABISchema is one generated JSON Schema document stored for a flavour.
type ABISchema struct {
	Flavour string
	Type    string
	Name    string
	Data    json.RawMessage
}

// ABISchemaKey uniquely identifies an ABI schema row.
type ABISchemaKey struct {
	Flavour string
	Type    string
	Name    string
}

func (s ABISchema) key() ABISchemaKey {
	return ABISchemaKey{Flavour: s.Flavour, Type: s.Type, Name: s.Name}
}

func validABISchemaType(t string) bool {
	switch t {
	case "event", "function", "error":
		return true
	}
	return false
}

func validateABISchema(s ABISchema) error {
	if strings.TrimSpace(s.Flavour) == "" {
		return errors.New("storage: abi schema flavour is required")
	}
	if !validABISchemaType(s.Type) {
		return fmt.Errorf("storage: invalid abi schema type %q (want event, function or error)", s.Type)
	}
	if strings.TrimSpace(s.Name) == "" {
		return errors.New("storage: abi schema name is required")
	}
	if len(s.Data) == 0 {
		return errors.New("storage: abi schema data is required")
	}
	var obj map[string]any
	if err := json.Unmarshal(s.Data, &obj); err != nil {
		return fmt.Errorf("storage: abi schema data is not valid JSON: %w", err)
	}
	if obj == nil {
		return errors.New("storage: abi schema data must be a JSON object")
	}
	return nil
}

func cloneRaw(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return nil
	}
	return append(json.RawMessage(nil), raw...)
}
