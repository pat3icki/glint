// SPDX-License-Identifier: MIT

package tests

import (
	"context"
	"fmt"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pat3icki/glint/flavours/glintdough"
	"github.com/pat3icki/glint/flavours/simulated"
	"github.com/pat3icki/glint/flavours/simulated/collateraltoken"
	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/storage"
)

// Enabled reports whether live PostgreSQL/Anvil tests should run.
func Enabled() bool { return os.Getenv("GLINT_LIVE") != "" }

// FlavourSpec is the live-test recipe for one flavour. Every generic live test
// iterates AllFlavours(), so registering a new flavour here automatically
// extends blockchain, ingest, server and storage coverage to it.
type FlavourSpec struct {
	// Name equals blockchain.Plugin.FlavourName(), e.g. "glintdough".
	Name string
	// CollateralKey is passed to Deployer.AddCollateralToken.
	CollateralKey string
	// MintQuantity is the number of vouchers minted to each recipient.
	MintQuantity *big.Int
	// NewDeployer builds the flavour's simulated.Flavour implementation for
	// the live Anvil client and transactor.
	NewDeployer func(auth *bind.TransactOpts, client bind.ContractBackend) simulated.Flavour
	// NewPlugin builds the configured blockchain.Plugin for the deployed address.
	NewPlugin func(addr common.Address, network string, chainID uint64) blockchain.Plugin
	// CallSample returns a known-good read call (method, params, ABI-encoded
	// result) used by registry and HTTP API live tests.
	CallSample func(f *LiveFixture) (method string, params any, want []byte)
}

// LiveFixture is a fresh flavour deployment on Anvil and its registered state
// in PostgreSQL.
type LiveFixture struct {
	*Clients
	Spec         FlavourSpec
	Deployer     simulated.Flavour
	Plugin       blockchain.Plugin
	Registry     *blockchain.Registry
	Transactor   *bind.TransactOpts
	Collateral   common.Address
	Token        *collateraltoken.CollateralToken
	DeployTx     *types.Transaction
	CollateralTx *types.Transaction
	Recipients   []common.Address
}

// Close releases the fixture's Ethereum and PostgreSQL clients.
func (f *LiveFixture) Close() error {
	if f == nil {
		return nil
	}
	return f.Clients.Close()
}

// AllFlavours returns the live-test recipes for every supported flavour.
// Adding a new flavour here extends every generic live test suite.
func AllFlavours() []FlavourSpec {
	return []FlavourSpec{GlintdoughFlavour()}
}

// GlintdoughFlavour returns the live-test recipe for GlintDough.
func GlintdoughFlavour() FlavourSpec {
	return FlavourSpec{
		Name:          "glintdough",
		CollateralKey: "glint_usd",
		MintQuantity:  big.NewInt(5),
		NewDeployer: func(auth *bind.TransactOpts, client bind.ContractBackend) simulated.Flavour {
			return &glintdough.Deployer{
				Transact: auth,
				Client:   client,
				Constructor: glintdough.DeployConstructor{
					URI:                    "ipfs://glintdough",
					FeesDistinationAddress: auth.From,
				},
			}
		},
		NewPlugin: func(addr common.Address, network string, chainID uint64) blockchain.Plugin {
			return glintdough.New(&glintdough.Config{
				Contract: addr,
				Network:  network,
				ChainID:  chainID,
			})
		},
		CallSample: func(f *LiveFixture) (string, any, []byte) {
			d, ok := f.Deployer.(*glintdough.Deployer)
			if !ok || d.TokenID == nil || len(f.Recipients) == 0 {
				return "", nil, nil
			}
			return "balanceOf",
				[]any{strings.ToLower(f.Recipients[0].Hex()), d.TokenID.String()},
				common.LeftPadBytes(f.Spec.MintQuantity.Bytes(), 32)
		},
	}
}

// ForEachFlavour runs fn once per registered flavour with a fresh LiveFixture,
// or skips when GLINT_LIVE is not set.
func ForEachFlavour(t *testing.T, fn func(t *testing.T, f *LiveFixture)) {
	t.Helper()
	if !Enabled() {
		t.Skip("GLINT_LIVE is not set; skipping live PostgreSQL/Anvil tests")
	}
	specs := AllFlavours()
	if len(specs) == 0 {
		t.Fatal("tests: AllFlavours is empty")
	}
	for _, spec := range specs {
		t.Run(spec.Name, func(t *testing.T) {
			f, err := DeployFlavour(context.Background(), spec)
			if err != nil {
				t.Fatalf("DeployFlavour(%s): %v", spec.Name, err)
			}
			t.Cleanup(func() { _ = f.Close() })
			fn(t, f)
		})
	}
}

// DeployFlavour resets PostgreSQL, deploys spec's contracts on Anvil, mints
// vouchers to the Anvil dev wallets and registers the flavour, ABI schemas and
// contract row in PostgreSQL.
func DeployFlavour(ctx context.Context, spec FlavourSpec) (*LiveFixture, error) {
	if spec.Name == "" || spec.NewDeployer == nil || spec.NewPlugin == nil {
		return nil, fmt.Errorf("tests: incomplete flavour spec %q", spec.Name)
	}
	quantity := spec.MintQuantity
	if quantity == nil || quantity.Sign() <= 0 {
		return nil, fmt.Errorf("tests: flavour %s: mint quantity must be positive", spec.Name)
	}

	if err := ResetDatabase(ctx); err != nil {
		return nil, err
	}
	clients, err := GetClients(ctx)
	if err != nil {
		return nil, err
	}
	closeOnErr := func(err error) (*LiveFixture, error) {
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

	deployer := spec.NewDeployer(auth, eth)
	deployer.SetClient(eth)
	deployer.SetTransactOpts(auth)
	p, deployTx, err := deployer.Depolyed()
	if err != nil {
		return closeOnErr(fmt.Errorf("tests: deploy %s: %w", spec.Name, err))
	}
	receipt, err := bind.WaitMined(ctx, eth, deployTx)
	if err != nil {
		return closeOnErr(fmt.Errorf("tests: wait %s deployment: %w", spec.Name, err))
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		return closeOnErr(fmt.Errorf("tests: %s deployment failed: status %d", spec.Name, receipt.Status))
	}
	if p.Address() != receipt.ContractAddress {
		return closeOnErr(fmt.Errorf("tests: plugin address = %s, want %s", p.Address(), receipt.ContractAddress))
	}

	symbol, err := token.Symbol(&bind.CallOpts{Context: ctx})
	if err != nil {
		return closeOnErr(fmt.Errorf("tests: collateral symbol: %w", err))
	}
	decimals, err := token.Decimals(&bind.CallOpts{Context: ctx})
	if err != nil {
		return closeOnErr(fmt.Errorf("tests: collateral decimals: %w", err))
	}
	if err := deployer.AddCollateralToken(spec.CollateralKey, collateral, symbol, decimals); err != nil {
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
	if err := deployer.Mint(quantity, recipients); err != nil {
		return closeOnErr(fmt.Errorf("tests: mint vouchers: %w", err))
	}

	plugin := spec.NewPlugin(p.Address(), network(), chainID())
	plugin.SetContractID(uuid.New())
	if err := store.Flavour.Register(ctx, plugin); err != nil {
		return closeOnErr(fmt.Errorf("tests: register flavour: %w", err))
	}
	schemas := make([]storage.ABISchema, 0, len(plugin.ABISchemas()))
	for _, s := range plugin.ABISchemas() {
		schemas = append(schemas, storage.ABISchema{
			FlavourName:     s.FlavourName,
			Type:            s.Type,
			Name:            s.Name,
			Data:            s.Data,
			CallKind:        s.CallKind,
			StateMutability: s.StateMutability,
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

	return &LiveFixture{
		Clients:      clients,
		Spec:         spec,
		Deployer:     deployer,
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

// insertContract creates the issuer and contract rows that tie plugin.ContractID() to
// the deployed address, which the ingest pipeline requires.
func insertContract(ctx context.Context, eth *ethclient.Client, p blockchain.Plugin, deployTx *types.Transaction) error {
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
		SELECT $1, $2, id, $3, $4, $5, $6, $7, '{}'::jsonb
		FROM blockchain.glint_flavours WHERE flavour_name = $8
		ON CONFLICT (id) DO NOTHING`,
		p.ContractID().String(), issuerID, p.DisplayName()+" Live", p.Network(),
		strings.ToLower(p.Address().Hex()), strings.ToLower(deployTx.Hash().Hex()),
		int64(receipt.BlockNumber.Uint64()), p.FlavourName())
	if err != nil {
		return fmt.Errorf("tests: insert contract: %w", err)
	}
	return nil
}
