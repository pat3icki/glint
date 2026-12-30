// SPDX-License-Identifier: MIT

package glintdough

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/google/uuid"

	"github.com/pat3icki/glint/pkg/blockchain"
)

func TestNewIsEncapsulated(t *testing.T) {
	first, second := New(nil), New(nil)
	if reflect.ValueOf(first.schemas).Pointer() == reflect.ValueOf(second.schemas).Pointer() {
		t.Fatal("plugins share schema state")
	}
	first.schemas["URI"] = nil
	if second.schemaLocked("URI") == nil {
		t.Fatal("modifying one plugin changed another")
	}
}

func TestAddressAndABI(t *testing.T) {
	p := New(nil)
	if p.Address() != (common.Address{}) {
		t.Fatalf("initial address = %s, want zero address", p.Address().Hex())
	}

	address := common.HexToAddress(callContractAddress)
	p.SetAddress(address)
	if p.Address() != address {
		t.Fatalf("address = %s, want %s", p.Address().Hex(), address.Hex())
	}

	if _, ok := p.ABI().Methods["exists"]; !ok {
		t.Fatal("parsed ABI has no exists method")
	}
}

func TestPluginIdentity(t *testing.T) {
	p := New(&Config{Network: "sepolia", ChainID: 11155111})
	addr := common.HexToAddress("0x00000000000000000000000000000000000000aB")
	p.SetAddress(addr)

	if got := p.FlavourName(); got != "glintdough" {
		t.Fatalf("FlavourName = %q, want glintdough", got)
	}
	if want := blockchain.FlavourKey("sepolia", addr); p.FlavourKey() != want {
		t.Fatalf("FlavourKey = %q, want %q", p.FlavourKey(), want)
	}
	if p.ID() != uuid.Nil {
		t.Fatalf("initial ID = %s, want uuid.Nil", p.ID())
	}
	id := uuid.New()
	p.SetID(id)
	if p.ID() != id {
		t.Fatalf("ID = %s, want %s", p.ID(), id)
	}
}

func TestConcurrentAccess(t *testing.T) {
	p, _ := newCallTestPlugin(t)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				_ = p.ConfigSchema()
				_ = p.ABI()
				_ = p.EventTypes()
				_ = p.EntityTypes()
				if _, err := p.EncodeCaller("exists", []any{"gold-card"}); err != nil {
					t.Errorf("Call: %v", err)
					return
				}
				if _, err := p.DecodeEvent(context.Background(), ethtypes.Log{}); !errors.Is(err, blockchain.ErrUnknownEvent) {
					t.Errorf("DecodeEvent error = %v, want ErrUnknownEvent", err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
