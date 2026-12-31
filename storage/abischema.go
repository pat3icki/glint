// SPDX-License-Identifier: MIT

package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/pat3icki/glint/pkg/abischema"
)

// ErrABISchemaNotFound is returned when no ABI schema matches the requested key.
var ErrABISchemaNotFound = errors.New("storage: abi schema not found")

// ErrFlavourNotFound is returned when a flavour lookup has no match.
var ErrFlavourNotFound = errors.New("storage: flavour not found")

// ABISchema is one generated JSON Schema document stored for a flavour.
// FlavourName is the plugin's FlavourName(), matching glint_flavours.flavour_name.
// CallKind and StateMutability are "none" for event/error schemas; function
// schemas carry the ABI-derived execution metadata.
type ABISchema struct {
	FlavourName     string
	Type            string
	Name            string
	Data            json.RawMessage
	CallKind        string
	StateMutability string
}

// ABISchemaKey uniquely identifies an ABI schema row.
type ABISchemaKey struct {
	FlavourName string
	Type        string
	Name        string
}

func (s ABISchema) key() ABISchemaKey {
	return ABISchemaKey{FlavourName: s.FlavourName, Type: s.Type, Name: s.Name}
}

func validABISchemaType(t string) bool {
	switch t {
	case "event", "function", "error":
		return true
	}
	return false
}

func validABICallKind(k string) bool {
	switch k {
	case abischema.CallKindNone, abischema.CallKindCaller, abischema.CallKindTransact:
		return true
	}
	return false
}

func validABIStateMutability(m string) bool {
	switch m {
	case abischema.MutabilityNone, abischema.MutabilityPure, abischema.MutabilityView,
		abischema.MutabilityNonpayable, abischema.MutabilityPayable:
		return true
	}
	return false
}

// validABISchemaExecutionMeta mirrors the Postgres check constraints:
// non-function rows have 'none' for both fields, while function rows pair
// 'caller' with pure/view and 'transact' with nonpayable/payable.
func validABISchemaExecutionMeta(typ, callKind, mutability string) bool {
	if typ != "function" {
		return callKind == abischema.CallKindNone && mutability == abischema.MutabilityNone
	}
	if callKind == abischema.CallKindNone || mutability == abischema.MutabilityNone {
		return false // legacy/unknown function metadata must be regenerated
	}
	return (callKind == abischema.CallKindCaller &&
		(mutability == abischema.MutabilityPure || mutability == abischema.MutabilityView)) ||
		(callKind == abischema.CallKindTransact &&
			(mutability == abischema.MutabilityNonpayable || mutability == abischema.MutabilityPayable))
}

// normalizeABISchemaExecutionMeta fills omitted metadata with "none" so
// callers registering event/error schemas need not set it explicitly.
func normalizeABISchemaExecutionMeta(s *ABISchema) {
	if s.CallKind == "" {
		s.CallKind = abischema.CallKindNone
	}
	if s.StateMutability == "" {
		s.StateMutability = abischema.MutabilityNone
	}
}

func validateABISchema(s ABISchema) error {
	if strings.TrimSpace(s.FlavourName) == "" {
		return errors.New("storage: abi schema flavour name is required")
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
	if !validABICallKind(s.CallKind) {
		return fmt.Errorf("storage: invalid abi schema call_kind %q (want none, caller or transact)", s.CallKind)
	}
	if !validABIStateMutability(s.StateMutability) {
		return fmt.Errorf("storage: invalid abi schema state_mutability %q (want none, pure, view, nonpayable or payable)", s.StateMutability)
	}
	if !validABISchemaExecutionMeta(s.Type, s.CallKind, s.StateMutability) {
		return fmt.Errorf("storage: inconsistent abi schema execution metadata %q/%q for type %q",
			s.CallKind, s.StateMutability, s.Type)
	}
	return nil
}

func cloneRaw(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return nil
	}
	return append(json.RawMessage(nil), raw...)
}
