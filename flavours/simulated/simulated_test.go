// SPDX-License-Identifier: MIT

package simulated_test

import (
	"context"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	ethsim "github.com/ethereum/go-ethereum/ethclient/simulated"
	"github.com/google/uuid"

	"github.com/pat3icki/glint/flavours/glintdough"
	"github.com/pat3icki/glint/flavours/simulated"
	"github.com/pat3icki/glint/pkg/blockchain/ingest"
)

func TestWalletsAddresses(t *testing.T) {
	w, err := simulated.DefaultWallets()()
	if err != nil {
		t.Fatalf("DefaultWallets: %v", err)
	}
	addresses := w.Addresses()
	if len(addresses) != len(w.PrivateKeys) || len(addresses) != 10 {
		t.Fatalf("Addresses len = %d, keys = %d, want 10", len(addresses), len(w.PrivateKeys))
	}
	for i, key := range w.PrivateKeys {
		want := crypto.PubkeyToAddress(key.PublicKey)
		if addresses[i] != want {
			t.Errorf("Addresses()[%d] = %s, want %s", i, addresses[i], want)
		}
		if got := w.Address(i); got != want {
			t.Errorf("Address(%d) = %s, want %s", i, got, want)
		}
	}
	auth, err := w.NewTransactor(0)
	if err != nil {
		t.Fatalf("NewTransactor(0): %v", err)
	}
	if w.Address(0) != auth.From {
		t.Fatalf("Address(0) = %s, want %s", w.Address(0), auth.From)
	}
	var _ common.Address = w.Address(0)
}

func TestWalletsAddressOutOfRange(t *testing.T) {
	w, err := simulated.DefaultWallets(2)()
	if err != nil {
		t.Fatalf("DefaultWallets(2): %v", err)
	}
	if got := len(w.Addresses()); got != 2 {
		t.Fatalf("Addresses len = %d, want 2", got)
	}
	for _, id := range []int{-1, 2} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Address(%d) did not panic", id)
				}
			}()
			_ = w.Address(id)
		}()
	}
}

// Both glintdough.Deploy and ingest.New accept bind.ContractBackend, so a
// simulated backend client can be used without a real Ethereum RPC endpoint.
func TestSimulatedBackendWithDeployAndIndexer(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	auth, err := bind.NewKeyedTransactorWithChainID(key, big.NewInt(1337))
	if err != nil {
		t.Fatalf("NewKeyedTransactorWithChainID: %v", err)
	}
	alloc := types.GenesisAlloc{
		auth.From: {Balance: new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil)},
	}
	backend := ethsim.NewBackend(alloc)
	defer func() { _ = backend.Close() }()

	client := backend.Client()
	p, tx, err := glintdough.Deploy(auth, client, glintdough.DeployConstructor{
		URI: "ipfs://glintdough",
	})
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	backend.Commit()

	receipt, err := client.TransactionReceipt(context.Background(), tx.Hash())
	if err != nil {
		t.Fatalf("TransactionReceipt: %v", err)
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		t.Fatalf("deploy receipt status = %d, want successful", receipt.Status)
	}
	if p.Address() != receipt.ContractAddress {
		t.Fatalf("plugin address = %s, want %s", p.Address(), receipt.ContractAddress)
	}

	p.SetContractID(uuid.New())
	idx := ingest.New(ingest.Config{IndexerName: "main"}, p, client, nil)
	s := idx.Status()
	wantKey := p.Network() + ":" + strings.ToLower(p.Address().Hex())
	if s.Key != wantKey || s.ContractID != p.ContractID() || s.IndexerName != "main" {
		t.Fatalf("indexer status identity = %+v, want key %q", s, wantKey)
	}
}
