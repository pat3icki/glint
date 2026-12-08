// Package abischema generates JSON Schema (draft 2020-12) documents from a
// go-ethereum ABI.
//
// Generate with EventType returns one compact schema per event, describing the
// decoded Data object and keyed by ABI event name. Generate with
// ExternalFunctionType returns one schema per ABI method, describing the params
// accepted by blockchain.Registry.Call and keyed by method name. Marshal
// renders either set as a single deterministic JSON document; WriteFile and
// Check generate and compare that document on disk. SchemaVersion is validated
// metadata only and does not alter the generated $id values.
package abischema

import "encoding/json"

// Options controls schema generation.
type Options struct {
	// Flavour is the plugin key used as the first segment of each schema $id,
	// for example "glintdough". It is required.
	Flavour string

	// SchemaVersion is the flavour's schema version. Zero means version 1.
	// It is validated but does not change the generated $id values.
	SchemaVersion int

	// SkipAnonymous skips anonymous events, which cannot be matched by topic0.
	// It has no effect for ExternalFunctionType. Without it, an anonymous
	// event is an error.
	SkipAnonymous bool

	// Overrides supplies human-readable metadata, keyed by ABI event or
	// method name depending on the Type passed to Generate.
	Overrides map[string]EventOverride

	// Validate, if set, checks each generated schema after overrides have been
	// applied. The name is the ABI event or method name.
	Validate func(name string, schema json.RawMessage) error
}

// EventOverride contains human-readable metadata for one generated schema.
// Empty fields leave the generated value unchanged.
type EventOverride struct {
	Title       string
	Description string

	// Properties maps input names to their descriptions. Keys must refer to
	// inputs that exist in the ABI event or method.
	Properties map[string]string
}
