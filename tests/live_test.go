// SPDX-License-Identifier: MIT

package tests

import (
	"context"
	"testing"
)

func TestFlavourCatalogue(t *testing.T) {
	specs := AllFlavours()
	if len(specs) == 0 {
		t.Fatal("AllFlavours is empty")
	}
	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		if spec.Name == "" || spec.CollateralKey == "" {
			t.Errorf("incomplete flavour spec: %+v", spec)
		}
		if seen[spec.Name] {
			t.Errorf("duplicate flavour %q", spec.Name)
		}
		seen[spec.Name] = true
		if spec.NewDeployer == nil || spec.NewPlugin == nil || spec.CallSample == nil {
			t.Errorf("flavour %s is missing a factory or call sample", spec.Name)
		}
		if spec.MintQuantity == nil || spec.MintQuantity.Sign() <= 0 {
			t.Errorf("flavour %s has non-positive mint quantity", spec.Name)
		}
	}
}

// Live tests require the container from Dockerfile to be running on the host
// with ports 5432 (Postgres) and 8545 (Anvil) published.
func TestLiveClients(t *testing.T) {
	if !Enabled() {
		t.Skip("GLINT_LIVE is not set; skipping live PostgreSQL/Anvil tests")
	}
	ctx := context.Background()

	eth, err := GetEthClient(ctx)
	if err != nil {
		t.Fatalf("GetEthClient: %v", err)
	}
	defer eth.Close()
	gotChain, err := eth.ChainID(ctx)
	if err != nil {
		t.Fatalf("ChainID: %v", err)
	}
	if gotChain.Uint64() != chainID() {
		t.Errorf("chain ID = %d, want %d", gotChain, chainID())
	}

	store, err := GetPostgresClient(ctx)
	if err != nil {
		t.Fatalf("GetPostgresClient: %v", err)
	}
	defer store.Close()

	auth, err := GetTransactor(ctx)
	if err != nil {
		t.Fatalf("GetTransactor: %v", err)
	}
	balance, err := eth.BalanceAt(ctx, auth.From, nil)
	if err != nil {
		t.Fatalf("BalanceAt: %v", err)
	}
	if balance.Sign() <= 0 {
		t.Errorf("Anvil account %s has no balance", auth.From)
	}

	w, err := GenerateWallet(ctx)
	if err != nil {
		t.Fatalf("GenerateWallet: %v", err)
	}
	wAuth, err := w.Transactor(ctx)
	if err != nil {
		t.Fatalf("Wallet.Transactor: %v", err)
	}
	if wAuth.From != w.Address {
		t.Errorf("transactor from = %s, want %s", wAuth.From, w.Address)
	}

	// Every wallet derived from the Dockerfile mnemonic is an Anvil dev
	// account pre-funded with ETH and can sign transactions.
	wallets, err := GenerateWalletsFromMnemonic(ctx)
	if err != nil {
		t.Fatalf("GenerateWalletsFromMnemonic: %v", err)
	}
	for _, w := range wallets {
		bal, err := eth.BalanceAt(ctx, w.Address, nil)
		if err != nil {
			t.Fatalf("BalanceAt(%s): %v", w.Address, err)
		}
		if bal.Sign() <= 0 {
			t.Errorf("mnemonic wallet %s has no ETH on Anvil", w.Address)
		}
		signer, err := w.Transactor(ctx)
		if err != nil {
			t.Fatalf("Wallet.Transactor(%s): %v", w.Address, err)
		}
		if signer.From != w.Address {
			t.Errorf("transactor from = %s, want %s", signer.From, w.Address)
		}
	}
}
