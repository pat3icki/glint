// SPDX-License-Identifier: MIT

package blockchain

import (
	"errors"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

func TestFlavourKeyHelper(t *testing.T) {
	got := FlavourKey("sepolia", common.HexToAddress("0xAbC"))
	want := "sepolia:0x0000000000000000000000000000000000000abc"
	if got != want {
		t.Fatalf("FlavourKey = %q, want %q", got, want)
	}
}

func TestRegistryLookupByFlavourKeyAndAddress(t *testing.T) {
	addr := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	p := &lookupTestPlugin{flavourName: "glintdough", network: "mainnet", address: addr}

	r := NewRegistry(nil)
	r.Register(p)

	key := FlavourKey("mainnet", addr)
	for _, q := range []string{key, addr.Hex(), "  " + addr.Hex() + "  "} {
		got, err := r.Lookup(q)
		if err != nil {
			t.Fatalf("Lookup(%q): %v", q, err)
		}
		if got != p {
			t.Fatalf("Lookup(%q) = %v, want registered plugin", q, got)
		}
	}

	if _, err := r.Lookup("other:0x00000000000000000000000000000000000000aa"); !errors.Is(err, ErrPluginNotFound) {
		t.Fatalf("Lookup(unknown key) error = %v, want ErrPluginNotFound", err)
	}
	if _, err := r.Lookup("0x00000000000000000000000000000000000000bb"); !errors.Is(err, ErrPluginNotFound) {
		t.Fatalf("Lookup(unknown address) error = %v, want ErrPluginNotFound", err)
	}
}

func TestRegistryLookupAmbiguousAddress(t *testing.T) {
	addr := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	mainnet := &lookupTestPlugin{flavourName: "glintdough", network: "mainnet", address: addr}
	sepolia := &lookupTestPlugin{flavourName: "glintdough", network: "sepolia", address: addr}

	r := NewRegistry(nil)
	r.Register(mainnet)
	r.Register(sepolia)

	if _, err := r.Lookup(addr.Hex()); !errors.Is(err, ErrPluginNotFound) {
		t.Fatalf("Lookup(ambiguous address) error = %v, want ErrPluginNotFound", err)
	}
	got, err := r.Lookup(FlavourKey("sepolia", addr))
	if err != nil || got != sepolia {
		t.Fatalf("Lookup(sepolia key) = (%v, %v), want sepolia plugin", got, err)
	}
}

type lookupTestPlugin struct {
	callTestPlugin
	flavourName string
	network     string
	address     common.Address
}

func (p *lookupTestPlugin) FlavourName() string     { return p.flavourName }
func (p *lookupTestPlugin) FlavourKey() string      { return FlavourKey(p.network, p.address) }
func (p *lookupTestPlugin) Network() string         { return p.network }
func (p *lookupTestPlugin) Address() common.Address { return p.address }
