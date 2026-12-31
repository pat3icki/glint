// Package abischema generates JSON Schema (draft 2020-12) documents from a
// go-ethereum ABI.
//
// Generate with EventType returns one compact schema per event, describing the
// decoded Data object and keyed by ABI event name. Generate with
// MethodType returns one schema per ABI method, describing the params
// accepted by blockchain.Registry.Call and keyed by method name. Generate with
// ErrorType returns one schema per custom error, describing the decoded revert
// arguments and keyed by error name. Marshal renders any
// of these sets as a single deterministic JSON document; WriteFile and Check generate and compare that document on disk. SchemaVersion is validated
// metadata only and does not alter the generated $id values.
package abischema

import "encoding/json"

// Options controls schema generation.
type Options struct {
	// FlavourName is the plugin's FlavourName() used as the first segment of
	// each schema $id, for example "glintdough". It matches
	// blockchain.glint_flavours.flavour_name and is required.
	FlavourName string

	// SchemaVersion is the flavour's schema version. Zero means version 1.
	// It is validated but does not change the generated $id values.
	SchemaVersion int

	// SkipAnonymous skips anonymous events, which cannot be matched by topic0.
	// It has no effect for MethodType or ErrorType. Without it, an anonymous
	// event is an error.
	SkipAnonymous bool

	// Overrides supplies human-readable metadata, keyed by ABI event,
	// method or error name depending on the Type passed to Generate.
	Overrides map[string]EventOverride

	// Validate, if set, checks each generated schema after overrides have been
	// applied. The name is the ABI event, method or error name.
	Validate func(name string, schema json.RawMessage) error
}

// EventOverride contains human-readable metadata for one generated schema.
// Empty fields leave the generated value unchanged.
type EventOverride struct {
	Title       string
	Description string

	// Properties maps input names to their descriptions. Keys must refer to
	// inputs that exist in the ABI event, method or error.
	Properties map[string]string
}
