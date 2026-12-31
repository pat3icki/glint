// SPDX-License-Identifier: MIT

package blockchain

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/google/uuid"
)

// Op describes how an EntityMutation should be applied.
type Op uint8

const (
	// OpUpsert inserts or updates an entity row.
	OpUpsert Op = iota + 1
	// OpDelete removes an entity row.
	OpDelete
)

// DecodedEvent is the canonical, database-ready representation of a single EVM log.
// All address/hash fields are stored as lower-case hex strings.
type DecodedEvent struct {
	// ContractID is the UUID of the contract row in blockchain.contracts.
	ContractID uuid.UUID
	// FlavourID is the UUID of the flavour row in blockchain.glint_flavours.
	FlavourID string
	// EventType is the name matching a row in blockchain.flavour_event_types.
	EventType string
	// SchemaVersion mirrors flavour_event_types.schema_version.
	SchemaVersion int

	// Chain provenance fields.
	TxHash         string // 0x-prefixed, lowercase
	LogIndex       int    // position within the transaction
	BlockNumber    int64
	BlockHash      string    // 0x-prefixed, lowercase; may be empty
	BlockTimestamp time.Time // zero if unknown
	Emitter        string    // 0x-prefixed, lowercase contract address

	// Topics contains the raw topic hex strings, index 0 is topic0 (event signature hash).
	Topics []string
	// Data holds the decoded event fields as a JSON-serialisable map.
	Data json.RawMessage
}

// EntityMutation describes a single write to blockchain.contract_entities.
type EntityMutation struct {
	Op            Op
	ContractID    uuid.UUID
	FlavourID     string
	EntityType    string
	EntityKey     string
	State         json.RawMessage
	SchemaVersion int
	// LastEventID is the id of the contract_events row that caused this mutation.
	LastEventID int64
	LastBlock   int64
}

// EntitySnapshot is a read-only view of a single blockchain.contract_entities row.
type EntitySnapshot struct {
	ContractID    uuid.UUID
	FlavourID     string
	EntityType    string
	EntityKey     string
	State         json.RawMessage
	SchemaVersion int
	LastEventID   int64
	LastBlock     int64
}

// EntityRef uniquely identifies an entity row.
type EntityRef struct {
	ContractID uuid.UUID
	EntityType string
	EntityKey  string
}

// FlavourDetails is the stored metadata for a registered flavour.
// A flavour is identified only by FlavourID (UUID) and FlavourName (unique string).
type FlavourDetails struct {
	FlavourID     string
	FlavourName   string
	DisplayName   string
	Description   string
	ABI           json.RawMessage
	ConfigSchema  json.RawMessage
	SchemaVersion int32
	IsActive      bool
	Network       string
	ChainID       uint64
}

// EventType describes a single event that a Plugin can emit.
type EventType struct {
	// Name matches flavour_event_types.event_type.
	Name string
	// Category is free-form; e.g. "collateral_token", "mint", "transfer".
	Category string
	// Topic0 is keccak256(event signature) in 0x-prefixed, lowercase hex.
	Topic0 string
	// ABIFragment is the single-event ABI fragment JSON (optional; stored for tooling).
	ABIFragment json.RawMessage
	// DataSchema is the JSON Schema (draft 2020-12) for the decoded Data field.
	DataSchema json.RawMessage
	// SchemaVersion matches flavour_event_types.schema_version.
	SchemaVersion int
}

// EntityType describes a derived-state object that a Plugin maintains.
type EntityType struct {
	// Name matches flavour_entity_types.entity_type.
	Name string
	// Description is human-readable.
	Description string
	// StateSchema is the JSON Schema (draft 2020-12) for the entity state object.
	StateSchema json.RawMessage
	// SchemaVersion matches flavour_entity_types.schema_version.
	SchemaVersion int
}

// ABISchema is a generated JSON Schema document for a flavour ABI item.
// It is suitable for registration in storage (flavour_abi_schemas).
// CallKind and StateMutability are "none" for event/error items; for function
// items they are derived from the ABI method's stateMutability (see
// pkg/abischema.MethodMeta) so consumers can choose eth_call vs transaction.
type ABISchema struct {
	FlavourName     string          // Plugin.FlavourName(), matches glint_flavours.flavour_name
	Type            string          // "event", "function", or "error"
	Name            string          // ABI item name
	Data            json.RawMessage // draft 2020-12 JSON Schema object
	CallKind        string          // "none", "caller", or "transact"
	StateMutability string          // "none", "pure", "view", "nonpayable", or "payable"
}

type OUTPUT_TYPE uint

const (
	OUTPUT_TYPE_TUPLE OUTPUT_TYPE = iota + 1
	OUTPUT_TYPE_MAP
)

var ErrNotMap = errors.New("output has unnamed or duplicate names, use Slice()")

type Output struct {
	type_t OUTPUT_TYPE
	Data   []byte
	Aug    abi.Arguments
}

// detectType: MAP only if every output has a unique, non-empty name
func detectType(Aug abi.Arguments) OUTPUT_TYPE {
	if len(Aug) == 0 {
		return OUTPUT_TYPE_TUPLE
	}
	seen := make(map[string]struct{}, len(Aug))
	for _, o := range Aug {
		if o.Name == "" {
			return OUTPUT_TYPE_TUPLE
		}
		if _, dup := seen[o.Name]; dup {
			return OUTPUT_TYPE_TUPLE
		}
		seen[o.Name] = struct{}{}
	}
	return OUTPUT_TYPE_MAP
}

func (o *Output) DetectType() {
	o.type_t = detectType(o.Aug)
}

func (o *Output) Decode() (any, error) {
	switch o.type_t {
	case OUTPUT_TYPE_MAP:
		m := make(map[string]interface{})
		if err := o.Aug.UnpackIntoMap(m, o.Data); err != nil {
			return nil, err
		}
		return m, nil
	default: // OUTPUT_TYPE_TUPLE
		return o.Aug.Unpack(o.Data)
	}
}

// Slice returns the decoded values in ABI order. Works for any output.
func (o *Output) Slice() ([]any, error) {
	return o.Aug.Unpack(o.Data)
}

// Map returns the decoded values keyed by output name.
// Returns ErrNotMap if any output is unnamed or names are duplicated.
func (o *Output) Map() (map[string]interface{}, error) {
	if o.type_t != OUTPUT_TYPE_MAP {
		return nil, ErrNotMap
	}
	m := make(map[string]interface{}, len(o.Aug))
	if err := o.Aug.UnpackIntoMap(m, o.Data); err != nil {
		return nil, err
	}
	return m, nil
}
