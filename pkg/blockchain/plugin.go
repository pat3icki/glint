// SPDX-License-Identifier: MIT

// Package blockchain provides the plugin framework for indexing EVM smart contracts.
//
// [Registry] is the main entry point: the application constructs it with its
// Ethereum client, registers plugins on it, and uses it for lookups and calls.
// Plugin packages have no registration side effects.
//
// Rule: this package only imports the leaf schema sub-package; sub-packages
// never import siblings.
package blockchain

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	gethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/google/uuid"

	"github.com/pat3icki/glint/pkg/blockchain/schema"
)

// Plugin is the interface every smart-contract family must implement.
// All methods must be safe for concurrent use and must not panic.
type Plugin interface {
	// FlavourName returns the unique flavour name stored in
	// blockchain.glint_flavours.flavour_name. Example: "glintdough".
	// It is the only string identity of a flavour; the other is FlavourID (UUID).
	FlavourName() string

	// ContractID returns the UUID of this contract's row in blockchain.contracts,
	// or uuid.Nil when it has not been set.
	ContractID() uuid.UUID

	// SetContractID sets the contract row UUID. Call it before creating an indexer.
	SetContractID(id uuid.UUID)

	// Network returns the blockchain network name (for example "ethereum").
	Network() string

	// ChainID returns the EVM chain ID for the network.
	ChainID() uint64

	// DisplayName returns the human-readable name stored in glint_flavours.display_name.
	DisplayName() string

	// Description returns the optional long description.
	Description() string

	// SchemaVersion returns the current schema version for this plugin.
	// Increment when DataSchema or StateSchema changes in a breaking way.
	SchemaVersion() int

	// ConfigSchema returns a JSON Schema (draft 2020-12) that validates
	// blockchain.contracts.config for this flavour.
	ConfigSchema() json.RawMessage

	// Address returns the deployed contract address for this flavour.
	// The blockchain package uses it as the target of every Call.
	Address() common.Address

	// ABI returns the parsed contract ABI. The store marshals it to JSON
	// for glint_flavours.abi; the blockchain package uses it to execute calls.
	ABI() abi.ABI

	// EventTypes returns metadata for every event this flavour can emit.
	EventTypes() []EventType

	// EntityTypes returns metadata for every derived-state object this flavour maintains.
	EntityTypes() []EntityType

	// ABISchemas returns generated ABI JSON Schemas (event/function/error)
	// for this flavour, suitable for registration in storage.
	ABISchemas() []ABISchema

	// DecodeEvent translates a raw EVM log into a DecodedEvent.
	// It returns [ErrUnknownEvent] if the log's topic0 does not match any event type.
	// Poisoned / malformed logs should return an error; the ingest pipeline will skip them.
	DecodeEvent(ctx context.Context, log gethtypes.Log) (*DecodedEvent, error)

	// Project maps a decoded event to zero or more entity mutations.
	// Mutations are applied atomically with the event by storage.Store.SaveEvent.
	Project(ctx context.Context, event *DecodedEvent) ([]EntityMutation, error)

	// FunctionSchema returns a draft 2020-12 JSON Schema for the params
	// accepted by EncodeCaller for method, or nil when method is not an
	// external function of this flavour. Registry.Call validates params against it.
	FunctionSchema(method string) json.RawMessage

	// EncodeCaller encodes method and params into ABI calldata for this flavour.
	// It performs no network I/O: only the blockchain package executes calls.
	// Implementations return [ErrUnknownMethod] or [ErrInvalidCallArgs].
	EncodeCaller(method string, params any) (output []byte, err error)

	EncodeTransact(method string, params any) ([]byte, error)
}

// Registry is the main framework object. It owns the Ethereum client used for
// contract calls and the set of registered plugins, keyed by FlavourName.
type Registry struct {
	mu          sync.RWMutex
	client      bind.ContractBackend
	plugins     map[string]Plugin
	schemaCache map[string]*schema.Schema
}

// NewRegistry returns an empty Registry backed by client. The client is the
// only Ethereum RPC dependency in the framework; plugins never see it.
func NewRegistry(client bind.ContractBackend) *Registry {
	return &Registry{
		client:      client,
		plugins:     make(map[string]Plugin),
		schemaCache: make(map[string]*schema.Schema),
	}
}

// Client returns the Ethereum client owned by the registry.
func (r *Registry) Client() bind.ContractCaller { return r.client }

// Register adds p to the registry, keyed by its FlavourName.
// It panics if a plugin with the same FlavourName is already registered.
func (r *Registry) Register(p Plugin) {
	name := strings.TrimSpace(p.FlavourName())
	if name == "" {
		panic("blockchain: plugin FlavourName must not be empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.plugins[name]; exists {
		panic(fmt.Sprintf("blockchain: plugin %q already registered", name))
	}
	r.plugins[name] = p
}

// Lookup returns the plugin for a flavour name or a contract address.
// Exact flavour-name matches take precedence; otherwise key is treated as a
// contract address (ambiguous if the same address is registered more than once).
func (r *Registry) Lookup(key string) (Plugin, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("%w: empty key", ErrPluginNotFound)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if p, ok := r.plugins[key]; ok {
		return p, nil
	}
	for k, v := range r.plugins {
		if strings.EqualFold(k, key) {
			return v, nil
		}
	}

	addr := strings.ToLower(key)
	var found Plugin
	for _, p := range r.plugins {
		if strings.ToLower(p.Address().Hex()) == addr {
			if found != nil {
				return nil, fmt.Errorf("%w: address %s is registered by multiple plugins; use flavour name", ErrPluginNotFound, key)
			}
			found = p
		}
	}
	if found == nil {
		return nil, fmt.Errorf("%w: %s", ErrPluginNotFound, key)
	}
	return found, nil
}

// All returns a snapshot of all registered plugins.
func (r *Registry) All() []Plugin {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Plugin, 0, len(r.plugins))
	for _, p := range r.plugins {
		out = append(out, p)
	}
	return out
}

func (r *Registry) Glint() *Glint { return &Glint{} }
