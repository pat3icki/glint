// SPDX-License-Identifier: MIT

package blockchain

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"testing"

	ethereum "github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	gethtypes "github.com/ethereum/go-ethereum/core/types"
)

type callTestPlugin struct {
	address common.Address

	gotMethod string
	gotParams any
	calldata  []byte
	err       error
}

var _ Plugin = (*callTestPlugin)(nil)

func (callTestPlugin) FlavourKey() string            { return "call-test" }
func (callTestPlugin) DisplayName() string           { return "Call test" }
func (callTestPlugin) Description() string           { return "" }
func (callTestPlugin) SchemaVersion() int            { return 1 }
func (callTestPlugin) ConfigSchema() json.RawMessage { return json.RawMessage(`{}`) }
func (callTestPlugin) ABI() abi.ABI                  { return abi.ABI{} }
func (callTestPlugin) EventTypes() []EventType       { return nil }
func (callTestPlugin) EntityTypes() []EntityType     { return nil }
func (callTestPlugin) DecodeEvent(context.Context, gethtypes.Log) (*DecodedEvent, error) {
	return nil, nil
}
func (callTestPlugin) Project(context.Context, *DecodedEvent) ([]EntityMutation, error) {
	return nil, nil
}
func (p *callTestPlugin) Address() common.Address { return p.address }
func (p *callTestPlugin) Call(method string, params any) ([]byte, error) {
	p.gotMethod = method
	p.gotParams = params
	if p.err != nil {
		return nil, p.err
	}
	return p.calldata, nil
}

type callTestBackend struct {
	out  []byte
	err  error
	to   common.Address
	data []byte
	ctx  context.Context
}

func (callTestBackend) CodeAt(context.Context, common.Address, *big.Int) ([]byte, error) {
	return []byte{0x01}, nil
}

func (b *callTestBackend) CallContract(ctx context.Context, call ethereum.CallMsg, _ *big.Int) ([]byte, error) {
	b.ctx = ctx
	if call.To != nil {
		b.to = *call.To
	}
	b.data = append([]byte(nil), call.Data...)
	if b.err != nil {
		return nil, b.err
	}
	return b.out, nil
}

func TestRegistryCall(t *testing.T) {
	address := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	calldata := []byte{0xde, 0xad, 0xbe, 0xef}
	output := []byte{0xca, 0xfe}

	p := &callTestPlugin{address: address, calldata: calldata}
	backend := &callTestBackend{out: output}
	r := NewRegistry(backend)
	r.Register(p)

	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "sentinel")
	params := []any{"7"}
	got, err := r.Call(ctx, "call-test", "balanceOf", params)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if string(got) != string(output) {
		t.Errorf("output = %x, want %x", got, output)
	}
	if p.gotMethod != "balanceOf" {
		t.Errorf("method = %q, want balanceOf", p.gotMethod)
	}
	if p.gotParams == nil {
		t.Error("params were not passed to the plugin")
	}
	if backend.to != address {
		t.Errorf("to = %s, want %s", backend.to.Hex(), address.Hex())
	}
	if string(backend.data) != string(calldata) {
		t.Errorf("calldata = %x, want %x", backend.data, calldata)
	}
	if backend.ctx != ctx {
		t.Error("context was not passed to the caller")
	}
}

func TestRegistryCallErrors(t *testing.T) {
	address := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	backend := &callTestBackend{out: []byte{0x01}}

	t.Run("missing plugin", func(t *testing.T) {
		r := NewRegistry(backend)
		_, err := r.Call(context.Background(), "missing", "paused", nil)
		if !errors.Is(err, ErrPluginNotFound) {
			t.Fatalf("error = %v, want ErrPluginNotFound", err)
		}
	})

	t.Run("nil client", func(t *testing.T) {
		r := NewRegistry(nil)
		r.Register(&callTestPlugin{address: address, calldata: []byte{0x01}})
		_, err := r.Call(context.Background(), "call-test", "paused", nil)
		if !errors.Is(err, ErrCallFailed) {
			t.Fatalf("error = %v, want ErrCallFailed", err)
		}
	})

	t.Run("no plugin address", func(t *testing.T) {
		r := NewRegistry(backend)
		r.Register(&callTestPlugin{calldata: []byte{0x01}})
		_, err := r.Call(context.Background(), "call-test", "paused", nil)
		if !errors.Is(err, ErrInvalidCallArgs) {
			t.Fatalf("error = %v, want ErrInvalidCallArgs", err)
		}
	})

	t.Run("plugin encode error", func(t *testing.T) {
		r := NewRegistry(backend)
		r.Register(&callTestPlugin{address: address, err: ErrUnknownMethod})
		_, err := r.Call(context.Background(), "call-test", "nope", nil)
		if !errors.Is(err, ErrUnknownMethod) {
			t.Fatalf("error = %v, want ErrUnknownMethod", err)
		}
	})

	t.Run("rpc error", func(t *testing.T) {
		rpcErr := errors.New("node unavailable")
		r := NewRegistry(&callTestBackend{err: rpcErr})
		r.Register(&callTestPlugin{address: address, calldata: []byte{0x01}})
		_, err := r.Call(context.Background(), "call-test", "paused", nil)
		if !errors.Is(err, ErrCallFailed) {
			t.Fatalf("error = %v, want ErrCallFailed", err)
		}
		if !errors.Is(err, rpcErr) {
			t.Errorf("error = %v, want wrapped rpc error", err)
		}
	})
}
