// SPDX-License-Identifier: MIT

package tests

import (
	"context"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/crypto"
)

func TestDockerfileEnv(t *testing.T) {
	env := dockerfileEnv()
	for _, key := range []string{
		"POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_DB", "POSTGRES_PORT",
		"ANVIL_PORT", "ANVIL_CHAIN_ID", "ANVIL_MNEMONIC",
	} {
		if env[key] == "" {
			t.Errorf("Dockerfile ENV %s not parsed", key)
		}
	}
	if got := env["ANVIL_MNEMONIC"]; strings.Contains(got, `"`) || len(strings.Fields(got)) != 12 {
		t.Errorf("ANVIL_MNEMONIC = %q, want 12 unquoted words", got)
	}
	if got := chainID(); got != 31337 {
		t.Errorf("chainID = %d, want 31337", got)
	}
	if got := postgresDSN(); !strings.HasPrefix(got, "postgres://") {
		t.Errorf("postgresDSN = %q, want postgres:// URL", got)
	}
}

func TestAnvilAccountDerivation(t *testing.T) {
	keyBytes, err := keyFromMnemonic(defaultAnvilMnemonic, 0)
	if err != nil {
		t.Fatalf("keyFromMnemonic: %v", err)
	}
	if got, want := hex.EncodeToString(keyBytes), "ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"; got != want {
		t.Errorf("account 0 key = %s, want %s", got, want)
	}
	key, err := crypto.ToECDSA(keyBytes)
	if err != nil {
		t.Fatalf("ToECDSA: %v", err)
	}
	if got, want := crypto.PubkeyToAddress(key.PublicKey).Hex(), "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266"; got != want {
		t.Errorf("account 0 address = %s, want %s", got, want)
	}
}

func TestGenerateWallets(t *testing.T) {
	ctx := context.Background()
	single, err := GenerateWallet(ctx)
	if err != nil {
		t.Fatalf("GenerateWallet: %v", err)
	}
	if single.PrivateKey == nil || single.Address != crypto.PubkeyToAddress(single.PrivateKey.PublicKey) {
		t.Fatalf("wallet address does not match private key")
	}

	wallets, err := GenerateWallets(ctx)
	if err != nil {
		t.Fatalf("GenerateWallets: %v", err)
	}
	if len(wallets) != walletCount() {
		t.Fatalf("got %d wallets, want %d", len(wallets), walletCount())
	}
	seen := make(map[string]bool, len(wallets)+1)
	for _, w := range wallets {
		if w.PrivateKey == nil || w.Address != crypto.PubkeyToAddress(w.PrivateKey.PublicKey) {
			t.Fatalf("wallet address does not match private key")
		}
		if seen[w.Address.Hex()] {
			t.Fatalf("duplicate wallet %s", w.Address)
		}
		seen[w.Address.Hex()] = true
	}
}

func TestGenerateWalletsFromMnemonic(t *testing.T) {
	ctx := context.Background()
	if mnemonic() == defaultAnvilMnemonic && accountIndex() == 0 {
		first, err := GenerateWalletFromMnemonic(ctx)
		if err != nil {
			t.Fatalf("GenerateWalletFromMnemonic: %v", err)
		}
		if got, want := hex.EncodeToString(crypto.FromECDSA(first.PrivateKey)),
			"ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"; got != want {
			t.Errorf("account 0 key = %s, want %s", got, want)
		}
		if got, want := first.Address.Hex(), "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266"; got != want {
			t.Errorf("account 0 address = %s, want %s", got, want)
		}
		key1, err := keyFromMnemonic(defaultAnvilMnemonic, 1)
		if err != nil {
			t.Fatalf("keyFromMnemonic(1): %v", err)
		}
		key, err := crypto.ToECDSA(key1)
		if err != nil {
			t.Fatalf("ToECDSA: %v", err)
		}
		if got, want := crypto.PubkeyToAddress(key.PublicKey).Hex(), "0x70997970C51812dc3A010C7d01b50e0d17dc79C8"; got != want {
			t.Errorf("account 1 address = %s, want %s", got, want)
		}
	}

	wallets, err := GenerateWalletsFromMnemonic(ctx)
	if err != nil {
		t.Fatalf("GenerateWalletsFromMnemonic: %v", err)
	}
	if len(wallets) != walletCount() {
		t.Fatalf("got %d wallets, want %d", len(wallets), walletCount())
	}
	seen := make(map[string]bool, len(wallets))
	for _, w := range wallets {
		if w.PrivateKey == nil || w.Address != crypto.PubkeyToAddress(w.PrivateKey.PublicKey) {
			t.Fatalf("wallet address does not match private key")
		}
		if seen[w.Address.Hex()] {
			t.Fatalf("duplicate wallet %s", w.Address)
		}
		seen[w.Address.Hex()] = true
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := GenerateWalletsFromMnemonic(canceled); err == nil {
		t.Error("GenerateWalletsFromMnemonic with canceled context returned nil error")
	}
}
