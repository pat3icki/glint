// SPDX-License-Identifier: MIT

package glintdough

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/google/uuid"

	bindings "github.com/pat3icki/glint/contract/out/bindings-go/glintdough"
	"github.com/pat3icki/glint/pkg/abischema"
	"github.com/pat3icki/glint/pkg/blockchain"
)

// Config configures a GlintDough plugin instance. When passed to New, its
// values are used for the plugin (as before). ABI/ConfigSchema/ABISchemas
// act as optional overrides; zero values fall back to embedded/generated data.
type Config struct {
	Contract     common.Address
	Network      string
	ChainID      uint64
	ABI          json.RawMessage
	ConfigSchema json.RawMessage
	ABISchemas   []blockchain.ABISchema
}

// pluginFiles holds the embedded config schema. go:embed requires a package
// scope destination; the bytes are copied into each plugin instance by New,
// so no mutable state is shared between instances.
//
//go:embed config_schema.json
var pluginFiles embed.FS

// GlintDoughPlugin is the Plugin implementation for the GlintDough contract
// family. All ABI data, schema metadata and lookup maps are instance state;
// mu guards them so a plugin can be shared by concurrent indexer and API
// goroutines.
type GlintDoughPlugin struct {
	mu sync.RWMutex

	id              uuid.UUID
	abi             abi.ABI
	address         common.Address
	network         string
	chainID         uint64
	topic0Map       map[string]string
	configSchema    json.RawMessage
	schemas         map[string]json.RawMessage
	functionSchemas map[string]json.RawMessage
	abiSchemas      []blockchain.ABISchema
}

// New returns a ready-to-use GlintDoughPlugin. When cfg is nil, the plugin is
// constructed with default metadata and no configured contract address.
// When cfg is non-nil, config values are used; ABI/ConfigSchema/ABISchemas
// act as optional overrides (zero values fall back to embedded/generated data).
// Registration is deliberately left to the application (see the server package);
// importing this package has no side effects.
func New(cfg *Config) *GlintDoughPlugin {
	p := &GlintDoughPlugin{
		topic0Map:       make(map[string]string),
		schemas:         make(map[string]json.RawMessage),
		functionSchemas: make(map[string]json.RawMessage),
	}

	var (
		parsedABI    *abi.ABI
		configSchema json.RawMessage
		abiSchemas   []blockchain.ABISchema
	)
	if cfg != nil {
		p.address = cfg.Contract
		p.network = cfg.Network
		p.chainID = cfg.ChainID
		configSchema = cloneRaw(cfg.ConfigSchema)
		abiSchemas = cloneABISchemas(cfg.ABISchemas)
		if len(cfg.ABI) > 0 {
			a, err := abi.JSON(bytes.NewReader(cfg.ABI))
			if err != nil {
				panic(fmt.Sprintf("glintdough: parse config ABI: %v", err))
			}
			parsedABI = &a
		}
	}

	if parsedABI == nil {
		a, err := bindings.GlintdoughMetaData.GetAbi()
		if err != nil {
			// The ABI is baked into the binary; a failure here is a build error.
			panic(fmt.Sprintf("glintdough: parse ABI: %v", err))
		}
		parsedABI = a
	}
	p.abi = *parsedABI
	for name, event := range p.abi.Events {
		p.topic0Map[event.ID.Hex()] = name
	}

	if len(configSchema) == 0 {
		configSchema = mustReadPluginFile("config_schema.json")
	}
	p.configSchema = configSchema

	eventSchemas, err := GenerateEventSchema(parsedABI)
	if err != nil {
		// The ABI is baked into the binary; a failure here is a build error.
		panic(fmt.Sprintf("glintdough: generate event schemas: %v", err))
	}
	for name, raw := range eventSchemas {
		p.schemas[name] = raw
	}

	functionSchemas, err := GenerateMethodSchema(parsedABI)
	if err != nil {
		panic(fmt.Sprintf("glintdough: generate function schemas: %v", err))
	}
	p.functionSchemas = functionSchemas

	if len(abiSchemas) == 0 {
		abiSchemas = mustGenerateABISchemas(parsedABI, eventSchemas, functionSchemas)
	}
	p.abiSchemas = abiSchemas
	return p
}

// SetAddress sets the deployed contract address for this flavour. It is
// normally called by the server before registration; the write lock also
// makes it safe to change while the plugin is in use.
func (p *GlintDoughPlugin) SetAddress(address common.Address) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.address = address
}

// ContractID implements blockchain.Plugin.
func (p *GlintDoughPlugin) ContractID() uuid.UUID {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.id
}

// SetContractID implements blockchain.Plugin.
func (p *GlintDoughPlugin) SetContractID(id uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.id = id
}

func mustReadPluginFile(name string) json.RawMessage {
	data, err := pluginFiles.ReadFile(name)
	if err != nil {
		panic(fmt.Sprintf("glintdough: read embedded %s: %v", name, err))
	}
	return json.RawMessage(data)
}

// FlavourName implements blockchain.Plugin.
func (p *GlintDoughPlugin) FlavourName() string { return flavourName }

// Network implements blockchain.Plugin.
func (p *GlintDoughPlugin) Network() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.network
}

// ChainID implements blockchain.Plugin.
func (p *GlintDoughPlugin) ChainID() uint64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.chainID
}

// DisplayName implements blockchain.Plugin.
func (p *GlintDoughPlugin) DisplayName() string { return "GlintDough" }

// Description implements blockchain.Plugin.
func (p *GlintDoughPlugin) Description() string {
	return "ERC-1155 collateral-backed gift card contract. " +
		"Each voucher type is backed 1:1 by a registered ERC-20 collateral token."
}

// SchemaVersion implements blockchain.Plugin.
func (p *GlintDoughPlugin) SchemaVersion() int { return 1 }

// ConfigSchema implements blockchain.Plugin.
func (p *GlintDoughPlugin) ConfigSchema() json.RawMessage {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return cloneRaw(p.configSchema)
}

// Address implements blockchain.Plugin.
func (p *GlintDoughPlugin) Address() common.Address {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.address
}

// ABI implements blockchain.Plugin. The ABI is immutable after New, so the
// parsed value can be returned directly without copying.
func (p *GlintDoughPlugin) ABI() abi.ABI {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.abi
}

// FunctionSchema implements blockchain.Plugin. It returns a copy of the
// call-parameter schema for method, or nil when the ABI has no external
// function with that name.
func (p *GlintDoughPlugin) FunctionSchema(method string) json.RawMessage {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return cloneRaw(p.functionSchemas[method])
}

// EventTypes implements blockchain.Plugin.
func (p *GlintDoughPlugin) EventTypes() []blockchain.EventType {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.eventTypesLocked()
}

// EntityTypes implements blockchain.Plugin.
func (p *GlintDoughPlugin) EntityTypes() []blockchain.EntityType {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.entityTypesLocked()
}

// ABISchemas implements blockchain.Plugin.
func (p *GlintDoughPlugin) ABISchemas() []blockchain.ABISchema {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return cloneABISchemas(p.abiSchemas)
}

// DecodeEvent implements blockchain.Plugin.
func (p *GlintDoughPlugin) DecodeEvent(ctx context.Context, log ethtypes.Log) (*blockchain.DecodedEvent, error) {
	return p.decodeEvent(ctx, log)
}

// Project implements blockchain.Plugin. Projection is stateless, so it does
// not need the plugin's lock.
func (p *GlintDoughPlugin) Project(ctx context.Context, event *blockchain.DecodedEvent) ([]blockchain.EntityMutation, error) {
	return project(ctx, event)
}

// method returns a copy of an ABI method under the plugin's read lock.
func (p *GlintDoughPlugin) method(name string) (abi.Method, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	m, ok := p.abi.Methods[name]
	return m, ok
}

func (p *GlintDoughPlugin) schemaLocked(name string) json.RawMessage {
	return cloneRaw(p.schemas[name])
}

func cloneRaw(b json.RawMessage) json.RawMessage {
	return append(json.RawMessage(nil), b...)
}

func cloneABISchemas(in []blockchain.ABISchema) []blockchain.ABISchema {
	if len(in) == 0 {
		return nil
	}
	out := make([]blockchain.ABISchema, len(in))
	for i, s := range in {
		out[i] = blockchain.ABISchema{
			FlavourName:     s.FlavourName,
			Type:            s.Type,
			Name:            s.Name,
			Data:            cloneRaw(s.Data),
			CallKind:        s.CallKind,
			StateMutability: s.StateMutability,
		}
	}
	return out
}

func mustGenerateABISchemas(a *abi.ABI, eventSchemas, functionSchemas map[string]json.RawMessage) []blockchain.ABISchema {
	errorSchemas, err := GenerateErrorSchema(a)
	if err != nil {
		panic(fmt.Sprintf("glintdough: generate error schemas: %v", err))
	}
	out := make([]blockchain.ABISchema, 0, len(eventSchemas)+len(functionSchemas)+len(errorSchemas))
	appendSchemas := func(typ string, m map[string]json.RawMessage, meta func(string) (abischema.CallKind, abischema.StateMutability)) {
		names := make([]string, 0, len(m))
		for name := range m {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			callKind, mutability := meta(name)
			out = append(out, blockchain.ABISchema{
				FlavourName:     flavourName,
				Type:            typ,
				Name:            name,
				Data:            cloneRaw(m[name]),
				CallKind:        callKind,
				StateMutability: mutability,
			})
		}
	}
	none := func(string) (abischema.CallKind, abischema.StateMutability) {
		return abischema.CallKindNone, abischema.MutabilityNone
	}
	methodMeta := func(name string) (abischema.CallKind, abischema.StateMutability) {
		return abischema.MethodMeta(a.Methods[name])
	}
	appendSchemas("event", eventSchemas, none)
	appendSchemas("function", functionSchemas, methodMeta)
	appendSchemas("error", errorSchemas, none)
	return out
}
