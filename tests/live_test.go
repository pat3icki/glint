// SPDX-License-Identifier: MIT

package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/jackc/pgx/v5"

	bindings "github.com/pat3icki/glint/contract/out/bindings-go/glintdough"
	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/pkg/blockchain/ingest"
	"github.com/pat3icki/glint/server"
)

// registryCaller adapts Registry.Call's *Output to the server's Caller interface.
type registryCaller struct{ *blockchain.Registry }

func (c registryCaller) Call(ctx context.Context, flavour, method string, params any) ([]byte, error) {
	out, err := c.Registry.Call(ctx, flavour, method, params)
	if err != nil {
		return nil, err
	}
	return out.Data, nil
}

// Live tests require the container from Dockerfile to be running on the host
// with ports 5432 (Postgres) and 8545 (Anvil) published.
func requireLive(t *testing.T) {
	t.Helper()
	if os.Getenv("GLINT_LIVE") == "" {
		t.Skip("GLINT_LIVE is not set; skipping live PostgreSQL/Anvil tests")
	}
}

func requireFixture(t *testing.T) *Fixture {
	t.Helper()
	requireLive(t)
	f, err := DeployFixture(context.Background())
	if err != nil {
		t.Fatalf("DeployFixture: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestLiveClients(t *testing.T) {
	requireLive(t)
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

func TestLiveDeployFixture(t *testing.T) {
	f := requireFixture(t)
	ctx := context.Background()

	contract, err := bindings.NewGlintdough(f.Plugin.Address(), f.Eth)
	if err != nil {
		t.Fatalf("NewGlintdough: %v", err)
	}
	callOpts := &bind.CallOpts{Context: ctx}
	role, err := contract.MINTERROLE(callOpts)
	if err != nil {
		t.Fatalf("MINTERROLE: %v", err)
	}
	hasRole, err := contract.HasRole(callOpts, role, f.Transactor.From)
	if err != nil {
		t.Fatalf("HasRole: %v", err)
	}
	if !hasRole {
		t.Error("deployer was not granted MINTER_ROLE")
	}
	for _, addr := range f.Recipients {
		bal, err := contract.BalanceOf(callOpts, addr, f.Deployer.TokenID)
		if err != nil {
			t.Fatalf("BalanceOf(%s): %v", addr, err)
		}
		if bal.Cmp(big.NewInt(5)) != 0 {
			t.Errorf("BalanceOf(%s) = %s, want 5", addr, bal)
		}
	}

	details, err := f.Store.Flavour.Get(ctx, f.Plugin.FlavourName())
	if err != nil {
		t.Fatalf("Flavour.Get: %v", err)
	}
	if details.Network != f.Plugin.Network() || details.ChainID != f.Plugin.ChainID() {
		t.Errorf("stored flavour network/chain = %q/%d, want %q/%d",
			details.Network, details.ChainID, f.Plugin.Network(), f.Plugin.ChainID())
	}
	schemas, err := f.Store.Flavour.ListABISchemasByFlavour(ctx, f.Plugin.FlavourName())
	if err != nil {
		t.Fatalf("ListABISchemasByFlavour: %v", err)
	}
	if len(schemas) == 0 {
		t.Error("no ABI schemas registered")
	}
}

func TestLiveIngest(t *testing.T) {
	f := requireFixture(t)
	ctx := context.Background()

	const indexerName = "live-test-indexer"
	idx := ingest.New(ingest.Config{IndexerName: indexerName}, f.Plugin, f.Eth, f.Store.Ingest)
	if err := idx.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}

	block, hash, err := f.Store.Ingest.GetCursor(ctx, f.Plugin.ID(), indexerName)
	if err != nil {
		t.Fatalf("GetCursor: %v", err)
	}
	if block == 0 || hash == "" {
		t.Errorf("cursor = (%d, %q), want advanced cursor", block, hash)
	}

	conn, err := pgx.Connect(ctx, postgresDSN())
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	defer conn.Close(ctx)

	var events, entities int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM blockchain.contract_events WHERE contract_id = $1`, f.Plugin.ID()).Scan(&events); err != nil {
		t.Fatalf("count events: %v", err)
	}
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM blockchain.contract_entities WHERE contract_id = $1`, f.Plugin.ID()).Scan(&entities); err != nil {
		t.Fatalf("count entities: %v", err)
	}
	if events == 0 {
		t.Error("no events ingested from Anvil logs")
	}
	if entities == 0 {
		t.Error("no entities projected from Anvil logs")
	}
}

func TestLiveServer(t *testing.T) {
	f := requireFixture(t)
	h := server.New(server.Config{}, registryCaller{f.Registry}, nil).Handler()

	check := func(method, path string, body any, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		var reader *bytes.Reader
		if body == nil {
			reader = bytes.NewReader(nil)
		} else {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			reader = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, reader)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != wantStatus {
			t.Fatalf("%s %s: status = %d, want %d; body = %s", method, path, rec.Code, wantStatus, rec.Body.String())
		}
		return rec
	}

	check(http.MethodGet, "/v1/healthz", nil, http.StatusNoContent)

	rec := check(http.MethodGet, "/v1/flavours", nil, http.StatusOK)
	var flavours []struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &flavours); err != nil {
		t.Fatalf("decode flavours: %v", err)
	}
	if len(flavours) != 1 || flavours[0].Key != f.Plugin.FlavourName() {
		t.Errorf("flavours = %+v, want [%s]", flavours, f.Plugin.FlavourName())
	}

	callPath := fmt.Sprintf("/v1/flavours/%s/call/balanceOf", f.Plugin.FlavourKey())
	params := []any{strings.ToLower(f.Recipients[0].Hex()), f.Deployer.TokenID.String()}
	rec = check(http.MethodPost, callPath, params, http.StatusOK)
	var resp struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode call response: %v", err)
	}
	if resp.Result != "0x"+fmt.Sprintf("%064x", 5) {
		t.Errorf("balanceOf result = %s, want 5", resp.Result)
	}

	check(http.MethodPost, fmt.Sprintf("/v1/flavours/%s/call/noSuchMethod", f.Plugin.FlavourKey()), nil, http.StatusNotFound)
	check(http.MethodPost, "/v1/flavours/unknown:0x0/call/balanceOf", nil, http.StatusNotFound)
	check(http.MethodPost, callPath, []any{"bad-address"}, http.StatusUnprocessableEntity)
}
