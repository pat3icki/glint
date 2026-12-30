// SPDX-License-Identifier: MIT

package glintdough

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"

	"github.com/pat3icki/glint/flavours/simulated"
	"github.com/pat3icki/glint/pkg/blockchain"
)

const callContractAddress = "0x00000000000000000000000000000000000000aa"

var _ blockchain.Plugin = (*GlintDoughPlugin)(nil)

func newCallTestPlugin(t *testing.T) (*GlintDoughPlugin, *simulated.Wallets) {
	deployer := new(Deployer)
	deployer.Constructor = DeployConstructor{
		URI: "ipfs://glintdough",
	}
	cfg := &simulated.Config{
		Log:     t,
		Flavour: deployer,
		Wallets: simulated.DefaultWallets(),
	}

	simulated.New(context.Background(), cfg)
	w, _ := cfg.Wallets()
	return deployer.Glint, w
}

func testMethod(t *testing.T, p *GlintDoughPlugin, name string) abi.Method {
	t.Helper()
	method, ok := p.method(name)
	if !ok {
		t.Fatalf("ABI has no method %q", name)
	}
	return method
}

func wantCallData(t *testing.T, p *GlintDoughPlugin, method string, values ...any) []byte {
	t.Helper()
	m := testMethod(t, p, method)
	packed, err := m.Inputs.Pack(values...)
	if err != nil {
		t.Fatalf("pack %s inputs: %v", method, err)
	}
	out := make([]byte, 0, len(m.ID)+len(packed))
	out = append(out, m.ID[:]...)
	return append(out, packed...)
}

func assertCalldata(t *testing.T, got, want []byte) {
	t.Helper()
	if !bytes.Equal(got, want) {
		t.Errorf("calldata = %x, want %x", got, want)
	}
}

func TestCallPositionalArgs(t *testing.T) {
	p, _ := newCallTestPlugin(t)
	account := "0x0000000000000000000000000000000000000002"
	want := wantCallData(t, p, "balanceOf", common.HexToAddress(account), big.NewInt(42))

	got, err := p.EncodeCaller("balanceOf", []any{account, "42"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	assertCalldata(t, got, want)
}

func TestCallNamedArgs(t *testing.T) {
	p, _ := newCallTestPlugin(t)
	want := wantCallData(t, p, "exists", "gold-card")

	got, err := p.EncodeCaller("exists", map[string]any{"key": "gold-card"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	assertCalldata(t, got, want)
}

func TestCallRawJSONArgs(t *testing.T) {
	p, _ := newCallTestPlugin(t)
	want := wantCallData(t, p, "exists", "gold-card")

	got, err := p.EncodeCaller("exists", json.RawMessage(`{"key":"gold-card"}`))
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	assertCalldata(t, got, want)
}

func TestCallTypedParams(t *testing.T) {
	p, _ := newCallTestPlugin(t)
	account := common.HexToAddress("0x0000000000000000000000000000000000000002")
	want := wantCallData(t, p, "balanceOf", account, big.NewInt(42))

	got, err := p.EncodeCaller("balanceOf", []any{account, big.NewInt(42)})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	assertCalldata(t, got, want)
}

func TestCallNoArgs(t *testing.T) {
	p, _ := newCallTestPlugin(t)
	want := wantCallData(t, p, "paused")

	got, err := p.EncodeCaller("paused", nil)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	assertCalldata(t, got, want)
}

func TestCallArrayArgs(t *testing.T) {
	p, _ := newCallTestPlugin(t)
	accounts := []common.Address{
		common.HexToAddress("0x0000000000000000000000000000000000000002"),
		common.HexToAddress("0x0000000000000000000000000000000000000003"),
	}
	ids := []*big.Int{big.NewInt(1), big.NewInt(2)}
	want := wantCallData(t, p, "balanceOfBatch", accounts, ids)

	got, err := p.EncodeCaller("balanceOfBatch", []any{
		[]string{
			"0x0000000000000000000000000000000000000002",
			"0x0000000000000000000000000000000000000003",
		},
		[]any{"1", 2},
	})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	assertCalldata(t, got, want)
}

func TestCallFixedBytes(t *testing.T) {
	p, _ := newCallTestPlugin(t)
	role := "0x" + strings.Repeat("ab", 32)
	want := wantCallData(t, p, "getRoleAdmin", common.HexToHash(role))

	got, err := p.EncodeCaller("getRoleAdmin", []any{role})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	assertCalldata(t, got, want)
}

func TestCallUnknownMethod(t *testing.T) {
	p, _ := newCallTestPlugin(t)
	_, err := p.EncodeCaller("verifyCardAuthenticity", nil)
	if !errors.Is(err, blockchain.ErrUnknownMethod) {
		t.Fatalf("error = %v, want ErrUnknownMethod", err)
	}
}

func TestCallInvalidArgs(t *testing.T) {
	cases := []struct {
		name   string
		method string
		params any
	}{
		{"wrong arg count", "exists", nil},
		{"wrong arg type", "exists", []any{7}},
		{"bad number", "uri", []any{"seven"}},
		{"overflowing uint8", "addCollateralToken", []any{"USDC", "0x0000000000000000000000000000000000000002", "USD Coin", 300}},
		{"bad json", "exists", json.RawMessage(`[`)},
		{"trailing json", "exists", json.RawMessage(`["a"] ["b"]`)},
		{"unmarshalable params", "exists", func() {}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newCallTestPlugin(t)
			_, err := p.EncodeCaller(tc.method, tc.params)
			if !errors.Is(err, blockchain.ErrInvalidCallArgs) {
				t.Fatalf("error = %v, want ErrInvalidCallArgs", err)
			}
		})
	}
}

// Canonical params (as produced by blockchain.Registry.Call) must encode to the
// same calldata as every other accepted spelling of the same call.
func TestCallCanonicalParamsMatchOtherForms(t *testing.T) {
	p, _ := newCallTestPlugin(t)
	account := "0x0000000000000000000000000000000000000002"
	want := wantCallData(t, p, "balanceOf", common.HexToAddress(account), big.NewInt(42))

	forms := map[string]any{
		"json.Number leaf": []any{account, json.Number("42")},
		"int leaf":         []any{account, 42},
		"uint64 leaf":      []any{account, uint64(42)},
		"float64 leaf":     []any{account, float64(42)},
		"hex string leaf":  []any{account, "0x2a"},
		"raw json":         json.RawMessage(`["` + account + `", 42]`),
		"typed (big.Int)":  []any{common.HexToAddress(account), big.NewInt(42)},
	}
	for name, params := range forms {
		t.Run(name, func(t *testing.T) {
			got, err := p.EncodeCaller("balanceOf", params)
			if err != nil {
				t.Fatalf("EncodeCaller: %v", err)
			}
			assertCalldata(t, got, want)
		})
	}
}

func TestCallCanonicalLargeUint256(t *testing.T) {
	p, _ := newCallTestPlugin(t)
	account := "0x0000000000000000000000000000000000000002"
	max := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	want := wantCallData(t, p, "balanceOf", common.HexToAddress(account), max)

	got, err := p.EncodeCaller("balanceOf", []any{account, json.Number(max.String())})
	if err != nil {
		t.Fatalf("EncodeCaller: %v", err)
	}
	assertCalldata(t, got, want)
}
