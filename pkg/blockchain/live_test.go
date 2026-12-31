// SPDX-License-Identifier: MIT

package blockchain_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/tests"
)

// Live registry and call tests run for every flavour in tests.AllFlavours().
func TestLiveRegistry(t *testing.T) {
	tests.ForEachFlavour(t, func(t *testing.T, f *tests.LiveFixture) {
		ctx := context.Background()
		p := f.Plugin
		reg := f.Registry

		if got, err := reg.Lookup(p.FlavourName()); err != nil || got != p {
			t.Fatalf("Lookup(%s) = %v, %v; want plugin", p.FlavourName(), got, err)
		}
		if got, err := reg.Lookup(p.Address().Hex()); err != nil || got != p {
			t.Fatalf("Lookup(%s) = %v, %v; want plugin", p.Address().Hex(), got, err)
		}
		if _, err := reg.Lookup("unknown-flavour"); !errors.Is(err, blockchain.ErrPluginNotFound) {
			t.Fatalf("Lookup(unknown) error = %v, want ErrPluginNotFound", err)
		}

		method, params, want := f.Spec.CallSample(f)
		if method == "" {
			t.Fatalf("flavour %s returned an empty call sample", f.Spec.Name)
		}
		for _, key := range []string{p.FlavourName(), p.Address().Hex()} {
			out, err := reg.Call(ctx, key, method, params)
			if err != nil {
				t.Fatalf("Call(%s, %s): %v", key, method, err)
			}
			if !bytes.Equal(out.Data, want) {
				t.Errorf("Call(%s, %s) = %x, want %x", key, method, out.Data, want)
			}
			if _, err := out.Decode(); err != nil {
				t.Errorf("Output.Decode(%s): %v", method, err)
			}
		}

		if _, err := reg.Call(ctx, p.FlavourName(), "noSuchMethod", nil); !errors.Is(err, blockchain.ErrUnknownMethod) {
			t.Errorf("Call(unknown method) error = %v, want ErrUnknownMethod", err)
		}
		if _, err := reg.Call(ctx, p.FlavourName(), method, json.RawMessage("not-json")); !errors.Is(err, blockchain.ErrInvalidCallArgs) {
			t.Errorf("Call(invalid params) error = %v, want ErrInvalidCallArgs", err)
		}

		if schema := p.FunctionSchema(method); len(schema) == 0 {
			t.Errorf("FunctionSchema(%s) is empty", method)
		}
		details, err := f.Store.Flavour.Get(ctx, p.FlavourName())
		if err != nil {
			t.Fatalf("Flavour.Get: %v", err)
		}
		if details.Network != p.Network() || details.ChainID != p.ChainID() {
			t.Errorf("stored flavour network/chain = %q/%d, want %q/%d",
				details.Network, details.ChainID, p.Network(), p.ChainID())
		}
		schemas, err := f.Store.Flavour.ListABISchemasByFlavour(ctx, p.FlavourName())
		if err != nil {
			t.Fatalf("ListABISchemasByFlavour: %v", err)
		}
		if len(schemas) == 0 {
			t.Error("no ABI schemas registered")
		}
	})
}
