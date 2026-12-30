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
	"github.com/google/uuid"
)

const callTestFlavourKey = "testnet:0x00000000000000000000000000000000000000aa"

type callTestPlugin struct {
	address common.Address

	flavourKey string
	gotMethod  string
	gotParams  any
	calldata   []byte
	err        error

	functionSchemas map[string]json.RawMessage
}

var _ Plugin = (*callTestPlugin)(nil)

func (callTestPlugin) FlavourName() string { return "call-test" }
func (p *callTestPlugin) FlavourKey() string {
	if p.flavourKey != "" {
		return p.flavourKey
	}
	return FlavourKey("testnet", p.address)
}
func (callTestPlugin) Network() string               { return "testnet" }
func (callTestPlugin) ChainID() uint64               { return 1 }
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
func (p *callTestPlugin) ID() uuid.UUID           { return uuid.Nil }
func (p *callTestPlugin) SetID(uuid.UUID)         {}
func (p *callTestPlugin) FunctionSchema(method string) json.RawMessage {
	return p.functionSchemas[method]
}

func (p *callTestPlugin) ABISchemas() []ABISchema { return nil }
func (p *callTestPlugin) EncodeCaller(method string, params any) ([]byte, error) {
	p.gotMethod = method
	p.gotParams = params
	if p.err != nil {
		return nil, p.err
	}
	return p.calldata, nil
}

func (p *callTestPlugin) EncodeTransact(method string, params any) ([]byte, error) {
	return p.EncodeCaller(method, params)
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

func (callTestBackend) PendingCodeAt(context.Context, common.Address) ([]byte, error) {
	return []byte{0x01}, nil
}

func (callTestBackend) EstimateGas(context.Context, ethereum.CallMsg) (uint64, error) {
	return 0, errors.New("not implemented")
}

func (callTestBackend) PendingNonceAt(context.Context, common.Address) (uint64, error) {
	return 0, nil
}

func (callTestBackend) SuggestGasPrice(context.Context) (*big.Int, error) {
	return big.NewInt(1), nil
}

func (callTestBackend) SuggestGasTipCap(context.Context) (*big.Int, error) {
	return big.NewInt(1), nil
}

func (callTestBackend) HeaderByNumber(context.Context, *big.Int) (*gethtypes.Header, error) {
	return nil, errors.New("not implemented")
}

func (callTestBackend) SendTransaction(context.Context, *gethtypes.Transaction) error {
	return errors.New("not implemented")
}

func (callTestBackend) TransactionByHash(context.Context, common.Hash) (*gethtypes.Transaction, bool, error) {
	return nil, false, errors.New("not implemented")
}

func (callTestBackend) FilterLogs(context.Context, ethereum.FilterQuery) ([]gethtypes.Log, error) {
	return nil, errors.New("not implemented")
}

func (callTestBackend) SubscribeFilterLogs(context.Context, ethereum.FilterQuery, chan<- gethtypes.Log) (ethereum.Subscription, error) {
	return nil, errors.New("not implemented")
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

	p := &callTestPlugin{flavourKey: callTestFlavourKey, address: address, calldata: calldata}
	backend := &callTestBackend{out: output}
	r := NewRegistry(backend)
	r.Register(p)

	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "sentinel")
	params := []any{"7"}
	got, err := r.Call(ctx, callTestFlavourKey, "balanceOf", params)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if string(got.Data) != string(output) {
		t.Errorf("output = %x, want %x", got.Data, output)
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
		r.Register(&callTestPlugin{flavourKey: callTestFlavourKey, address: address, calldata: []byte{0x01}})
		_, err := r.Call(context.Background(), callTestFlavourKey, "paused", nil)
		if !errors.Is(err, ErrCallFailed) {
			t.Fatalf("error = %v, want ErrCallFailed", err)
		}
	})

	t.Run("no plugin address", func(t *testing.T) {
		r := NewRegistry(backend)
		r.Register(&callTestPlugin{flavourKey: callTestFlavourKey, calldata: []byte{0x01}})
		_, err := r.Call(context.Background(), callTestFlavourKey, "paused", nil)
		if !errors.Is(err, ErrInvalidCallArgs) {
			t.Fatalf("error = %v, want ErrInvalidCallArgs", err)
		}
	})

	t.Run("plugin encode error", func(t *testing.T) {
		r := NewRegistry(backend)
		r.Register(&callTestPlugin{flavourKey: callTestFlavourKey, address: address, err: ErrUnknownMethod})
		_, err := r.Call(context.Background(), callTestFlavourKey, "nope", nil)
		if !errors.Is(err, ErrUnknownMethod) {
			t.Fatalf("error = %v, want ErrUnknownMethod", err)
		}
	})

	t.Run("rpc error", func(t *testing.T) {
		rpcErr := errors.New("node unavailable")
		r := NewRegistry(&callTestBackend{err: rpcErr})
		r.Register(&callTestPlugin{flavourKey: callTestFlavourKey, address: address, calldata: []byte{0x01}})
		_, err := r.Call(context.Background(), callTestFlavourKey, "paused", nil)
		if !errors.Is(err, ErrCallFailed) {
			t.Fatalf("error = %v, want ErrCallFailed", err)
		}
		if !errors.Is(err, rpcErr) {
			t.Errorf("error = %v, want wrapped rpc error", err)
		}
	})
}

const oneStringArgSchema = `{
  "type": "array",
  "prefixItems": [{"type": "string"}],
  "minItems": 1,
  "maxItems": 1
}`

func TestRegistryCallValidatesParamsAgainstFunctionSchema(t *testing.T) {
	address := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	output := []byte{0xca, 0xfe}
	p := &callTestPlugin{
		address:         address,
		calldata:        []byte{0xde, 0xad},
		functionSchemas: map[string]json.RawMessage{"balanceOf": json.RawMessage(oneStringArgSchema)},
	}
	r := NewRegistry(&callTestBackend{out: output})
	r.Register(p)

	got, err := r.Call(context.Background(), callTestFlavourKey, "balanceOf", []any{"7"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if string(got.Data) != string(output) {
		t.Errorf("output = %x, want %x", got.Data, output)
	}
	if p.gotMethod != "balanceOf" {
		t.Errorf("method = %q, want balanceOf", p.gotMethod)
	}

	// Compilation is cached; a second call must still validate and execute.
	if _, err := r.Call(context.Background(), callTestFlavourKey, "balanceOf", json.RawMessage(`["8"]`)); err != nil {
		t.Fatalf("second Call: %v", err)
	}
	if len(r.schemaCache) != 1 {
		t.Errorf("schema cache has %d entries, want 1", len(r.schemaCache))
	}
}

func TestRegistryCallRejectsParamsFailingFunctionSchema(t *testing.T) {
	address := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	cases := []struct {
		name   string
		params any
	}{
		{"wrong type", []any{7}},
		{"wrong count", []any{"7", "8"}},
		{"missing argument", nil},
		{"wrong shape", map[string]any{"arg0": "7"}},
		{"malformed raw json", json.RawMessage(`[`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &callTestPlugin{
				address:         address,
				calldata:        []byte{0x01},
				functionSchemas: map[string]json.RawMessage{"balanceOf": json.RawMessage(oneStringArgSchema)},
			}
			r := NewRegistry(&callTestBackend{out: []byte{0x01}})
			r.Register(p)

			_, err := r.Call(context.Background(), callTestFlavourKey, "balanceOf", tc.params)
			if !errors.Is(err, ErrInvalidCallArgs) {
				t.Fatalf("Call error = %v, want ErrInvalidCallArgs", err)
			}
			if p.gotMethod != "" {
				t.Errorf("plugin Call was invoked despite invalid params")
			}
		})
	}
}

func TestRegistryCallNilParamsForZeroArgMethod(t *testing.T) {
	address := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	p := &callTestPlugin{
		address:  address,
		calldata: []byte{0x01},
		functionSchemas: map[string]json.RawMessage{
			"paused": json.RawMessage(`{"type":"array","minItems":0,"maxItems":0}`),
		},
	}
	r := NewRegistry(&callTestBackend{out: []byte{0x02}})
	r.Register(p)
	if _, err := r.Call(context.Background(), callTestFlavourKey, "paused", nil); err != nil {
		t.Fatalf("Call: %v", err)
	}
}

func TestRegistryCallInvalidFunctionSchema(t *testing.T) {
	address := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	p := &callTestPlugin{
		address:         address,
		calldata:        []byte{0x01},
		functionSchemas: map[string]json.RawMessage{"paused": json.RawMessage(`{"type":`)},
	}
	r := NewRegistry(&callTestBackend{out: []byte{0x02}})
	r.Register(p)

	_, err := r.Call(context.Background(), callTestFlavourKey, "paused", nil)
	if !errors.Is(err, ErrInvalidCallArgs) {
		t.Fatalf("Call error = %v, want ErrInvalidCallArgs", err)
	}
	if p.gotMethod != "" {
		t.Error("plugin Call was invoked despite invalid function schema")
	}
}

// Registry.Call must hand the plugin the canonical form, and keep uint256
// values exact through validation and encoding.
func TestRegistryCallPassesCanonicalParams(t *testing.T) {
	address := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	max := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))

	p := &callTestPlugin{
		address:  address,
		calldata: []byte{0x01},
		functionSchemas: map[string]json.RawMessage{
			"f": json.RawMessage(`{"type":"array","prefixItems":[{"type":"integer"}],"minItems":1,"maxItems":1}`),
		},
	}
	r := NewRegistry(&callTestBackend{out: []byte{0x02}})
	r.Register(p)

	for name, params := range map[string]any{
		"raw json": json.RawMessage(`[` + max.String() + `]`),
		"big.Int":  []any{max},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := r.Call(context.Background(), callTestFlavourKey, "f", params); err != nil {
				t.Fatalf("Call: %v", err)
			}
			got, ok := p.gotParams.([]any)
			if !ok || len(got) != 1 {
				t.Fatalf("plugin got %#v, want one-element []any", p.gotParams)
			}
			if n, ok := got[0].(json.Number); !ok || n.String() != max.String() {
				t.Errorf("plugin got %#v, want json.Number(%s)", got[0], max)
			}
		})
	}
}

// BenchmarkRegistryCall measures the params path (normalise, validate, encode)
// against a stub backend, so network latency is excluded.
func BenchmarkRegistryCall(b *testing.B) {
	address := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	p := &callTestPlugin{
		address:  address,
		calldata: []byte{0x01},
		functionSchemas: map[string]json.RawMessage{
			"f": json.RawMessage(`{"type":"array","prefixItems":[{"type":"string"},{"type":"string"}],"minItems":2,"maxItems":2}`),
		},
	}
	r := NewRegistry(&callTestBackend{out: []byte{0x02}})
	r.Register(p)

	cases := map[string]any{
		"native slice": []any{"0x0000000000000000000000000000000000000002", "42"},
		"raw json":     json.RawMessage(`["0x0000000000000000000000000000000000000002","42"]`),
		"typed slice":  []string{"0x0000000000000000000000000000000000000002", "42"},
	}
	for name, params := range cases {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := r.Call(context.Background(), callTestFlavourKey, "f", params); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
