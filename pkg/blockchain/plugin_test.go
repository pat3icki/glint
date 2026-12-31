// SPDX-License-Identifier: MIT

package blockchain

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	gethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/google/uuid"
)

func TestRegistryLookupByFlavourNameAndAddress(t *testing.T) {
	addr := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	p := &lookupTestPlugin{flavourName: "glintdough", network: "mainnet", address: addr}

	r := NewRegistry(nil)
	r.Register(p)

	for _, q := range []string{"glintdough", "  GlintDough  ", addr.Hex(), "  " + addr.Hex() + "  "} {
		got, err := r.Lookup(q)
		if err != nil {
			t.Fatalf("Lookup(%q): %v", q, err)
		}
		if got != p {
			t.Fatalf("Lookup(%q) = %v, want registered plugin", q, got)
		}
	}

	if _, err := r.Lookup("unknown-flavour"); !errors.Is(err, ErrPluginNotFound) {
		t.Fatalf("Lookup(unknown flavour name) error = %v, want ErrPluginNotFound", err)
	}
	if _, err := r.Lookup("0x00000000000000000000000000000000000000bb"); !errors.Is(err, ErrPluginNotFound) {
		t.Fatalf("Lookup(unknown address) error = %v, want ErrPluginNotFound", err)
	}
}

func TestRegistryLookupAmbiguousAddress(t *testing.T) {
	addr := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	first := &lookupTestPlugin{flavourName: "glintdough", network: "mainnet", address: addr}
	second := &lookupTestPlugin{flavourName: "other", network: "sepolia", address: addr}

	r := NewRegistry(nil)
	r.Register(first)
	r.Register(second)

	if _, err := r.Lookup(addr.Hex()); !errors.Is(err, ErrPluginNotFound) {
		t.Fatalf("Lookup(ambiguous address) error = %v, want ErrPluginNotFound", err)
	}
	got, err := r.Lookup("other")
	if err != nil || got != second {
		t.Fatalf("Lookup(other) = (%v, %v), want second plugin", got, err)
	}
}

type lookupTestPlugin struct {
	flavourName string
	network     string
	address     common.Address
}

var _ Plugin = (*lookupTestPlugin)(nil)

func (p *lookupTestPlugin) FlavourName() string                   { return p.flavourName }
func (p *lookupTestPlugin) Network() string                       { return p.network }
func (p *lookupTestPlugin) ChainID() uint64                       { return 1 }
func (p *lookupTestPlugin) DisplayName() string                   { return p.flavourName }
func (p *lookupTestPlugin) Description() string                   { return "" }
func (p *lookupTestPlugin) SchemaVersion() int                    { return 1 }
func (p *lookupTestPlugin) ConfigSchema() json.RawMessage         { return json.RawMessage(`{}`) }
func (p *lookupTestPlugin) Address() common.Address               { return p.address }
func (p *lookupTestPlugin) ABI() abi.ABI                          { return abi.ABI{} }
func (p *lookupTestPlugin) EventTypes() []EventType               { return nil }
func (p *lookupTestPlugin) EntityTypes() []EntityType             { return nil }
func (p *lookupTestPlugin) ABISchemas() []ABISchema               { return nil }
func (p *lookupTestPlugin) ContractID() uuid.UUID                 { return uuid.Nil }
func (p *lookupTestPlugin) SetContractID(uuid.UUID)               {}
func (p *lookupTestPlugin) FunctionSchema(string) json.RawMessage { return nil }
func (p *lookupTestPlugin) EncodeCaller(string, any) ([]byte, error) {
	return nil, nil
}
func (p *lookupTestPlugin) EncodeTransact(string, any) ([]byte, error) {
	return nil, nil
}
func (p *lookupTestPlugin) DecodeEvent(context.Context, gethtypes.Log) (*DecodedEvent, error) {
	return nil, nil
}
func (p *lookupTestPlugin) Project(context.Context, *DecodedEvent) ([]EntityMutation, error) {
	return nil, nil
}
