// SPDX-License-Identifier: MIT

package tests

import (
	"context"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pat3icki/glint/flavours/glintdough"
	"github.com/pat3icki/glint/flavours/simulated/collateraltoken"
	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/storage"
)

// Fixture describes a fresh GlintDough deployment on Anvil and its registered
// state in PostgreSQL.
type Fixture struct {
	*Clients
	Deployer     *glintdough.Deployer
	Plugin       *glintdough.GlintDoughPlugin
	Registry     *blockchain.Registry
	Transactor   *bind.TransactOpts
	Collateral   common.Address
	Token        *collateraltoken.CollateralToken
	DeployTx     *types.Transaction
	CollateralTx *types.Transaction
	Recipients   []common.Address
}

// Close releases the fixture's Ethereum and PostgreSQL clients.
func (f *Fixture) Close() error {
	if f == nil {
		return nil
	}
	return f.Clients.Close()
}

// ResetDatabase drops the live-test tables so migrations can be re-applied
// from scratch. It does not touch Anvil state.
func ResetDatabase(ctx context.Context) error {
	conn, err := pgx.Connect(ctx, postgresDSN())
	if err != nil {
		return fmt.Errorf("tests: connect postgres for reset: %w", err)
	}
	defer conn.Close(ctx)

	for _, stmt := range []string{
		`DROP SCHEMA IF EXISTS blockchain CASCADE`,
		`DROP TABLE IF EXISTS public.issuers CASCADE`,
		`DROP TABLE IF EXISTS public.schema_migrations CASCADE`,
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("tests: reset database (%s): %w", stmt, err)
		}
	}
	return nil
}

// DeployFixture resets PostgreSQL, deploys CollateralToken and GlintDough to
// Anvil, registers the collateral/voucher and mints 5 vouchers to the first
// 10 Anvil accounts, then registers the flavour and contract in PostgreSQL.
func DeployFixture(ctx context.Context) (*Fixture, error) {
	if err := ResetDatabase(ctx); err != nil {
		return nil, err
	}
	clients, err := GetClients(ctx)
	if err != nil {
		return nil, err
	}
	closeOnErr := func(err error) (*Fixture, error) {
		_ = clients.Close()
		return nil, err
	}

	auth, err := GetTransactor(ctx)
	if err != nil {
		return closeOnErr(err)
	}
	eth := clients.Eth
	store := clients.Store

	collateral, collateralTx, token, err := collateraltoken.CreateToken(auth, eth)
	if err != nil {
		return closeOnErr(fmt.Errorf("tests: deploy collateral token: %w", err))
	}
	if _, err := bind.WaitMined(ctx, eth, collateralTx); err != nil {
		return closeOnErr(fmt.Errorf("tests: wait collateral token: %w", err))
	}

	d := &glintdough.Deployer{
		Transact: auth,
		Client:   eth,
		Constructor: glintdough.DeployConstructor{
			URI:                    "ipfs://glintdough",
			FeesDistinationAddress: auth.From,
		},
	}
	p, deployTx, err := d.Depolyed()
	if err != nil {
		return closeOnErr(fmt.Errorf("tests: deploy glintdough: %w", err))
	}
	if _, err := bind.WaitMined(ctx, eth, deployTx); err != nil {
		return closeOnErr(fmt.Errorf("tests: wait glintdough deployment: %w", err))
	}

	symbol, err := token.Symbol(&bind.CallOpts{Context: ctx})
	if err != nil {
		return closeOnErr(fmt.Errorf("tests: collateral symbol: %w", err))
	}
	decimals, err := token.Decimals(&bind.CallOpts{Context: ctx})
	if err != nil {
		return closeOnErr(fmt.Errorf("tests: collateral decimals: %w", err))
	}
	if err := d.AddCollateralToken("glint_usd", collateral, symbol, decimals); err != nil {
		return closeOnErr(fmt.Errorf("tests: add collateral token: %w", err))
	}

	wallets, err := GenerateWalletsFromMnemonic(ctx)
	if err != nil {
		return closeOnErr(err)
	}
	recipients := make([]common.Address, len(wallets))
	for i, w := range wallets {
		recipients[i] = w.Address
	}
	if err := d.Mint(big.NewInt(5), recipients); err != nil {
		return closeOnErr(fmt.Errorf("tests: mint vouchers: %w", err))
	}

	plugin := glintdough.New(&glintdough.Config{
		Contract: p.Address(),
		Network:  network(),
		ChainID:  chainID(),
	})
	plugin.SetID(uuid.New())
	if err := store.Flavour.Register(ctx, plugin); err != nil {
		return closeOnErr(fmt.Errorf("tests: register flavour: %w", err))
	}
	schemas := make([]storage.ABISchema, 0, len(plugin.ABISchemas()))
	for _, s := range plugin.ABISchemas() {
		schemas = append(schemas, storage.ABISchema{
			Flavour: s.Flavour,
			Type:    s.Type,
			Name:    s.Name,
			Data:    s.Data,
		})
	}
	if err := store.Flavour.UpdateABISchemas(ctx, schemas); err != nil {
		return closeOnErr(fmt.Errorf("tests: update abi schemas: %w", err))
	}
	if err := insertContract(ctx, eth, plugin, deployTx); err != nil {
		return closeOnErr(err)
	}

	registry := blockchain.NewRegistry(eth)
	registry.Register(plugin)

	return &Fixture{
		Clients:      clients,
		Deployer:     d,
		Plugin:       plugin,
		Registry:     registry,
		Transactor:   auth,
		Collateral:   collateral,
		Token:        token,
		DeployTx:     deployTx,
		CollateralTx: collateralTx,
		Recipients:   recipients,
	}, nil
}

// insertContract creates the issuer and contract rows that tie plugin.ID() to
// the deployed address, which the ingest pipeline requires.
func insertContract(ctx context.Context, eth *ethclient.Client, p *glintdough.GlintDoughPlugin, deployTx *types.Transaction) error {
	receipt, err := bind.WaitMined(ctx, eth, deployTx)
	if err != nil {
		return fmt.Errorf("tests: deployment receipt: %w", err)
	}
	conn, err := pgx.Connect(ctx, postgresDSN())
	if err != nil {
		return fmt.Errorf("tests: connect postgres for contract row: %w", err)
	}
	defer conn.Close(ctx)

	const issuerEmail = "live-tests@glint.local"
	var issuerID string
	err = conn.QueryRow(ctx, `
		INSERT INTO public.issuers (display_name, email, password_hash, organization_name)
		VALUES ('Live Tests', $1, 'not-used', 'Glint')
		ON CONFLICT (lower(email)) DO UPDATE SET display_name = EXCLUDED.display_name
		RETURNING id`, issuerEmail).Scan(&issuerID)
	if err != nil {
		return fmt.Errorf("tests: insert issuer: %w", err)
	}

	_, err = conn.Exec(ctx, `
		INSERT INTO blockchain.contracts
			(id, issuer_id, flavour_id, name, evm_network, evm_contract_address, deployment_tx_hash, deployed_block, config)
		SELECT $1, $2, id, 'GlintDough Live', $3, $4, $5, $6, '{}'::jsonb
		FROM blockchain.glint_flavours WHERE flavour_key = $7
		ON CONFLICT (id) DO NOTHING`,
		p.ID().String(), issuerID, p.Network(), strings.ToLower(p.Address().Hex()),
		strings.ToLower(deployTx.Hash().Hex()), int64(receipt.BlockNumber.Uint64()), p.FlavourName())
	if err != nil {
		return fmt.Errorf("tests: insert contract: %w", err)
	}
	return nil
}
