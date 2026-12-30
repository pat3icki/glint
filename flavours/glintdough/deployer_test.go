// SPDX-License-Identifier: MIT

package glintdough

import (
	"context"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	ethsimulated "github.com/ethereum/go-ethereum/ethclient/simulated"

	bindings "github.com/pat3icki/glint/contract/out/bindings-go/glintdough"
	"github.com/pat3icki/glint/flavours/simulated"
	"github.com/pat3icki/glint/flavours/simulated/collateraltoken"
)

// Voucher denomination is 100 * 10^decimals and creation fees are 1 * 10^decimals.
var (
	testUnit         = big.NewInt(1_000_000) // 10^6
	testDenomination = new(big.Int).Mul(big.NewInt(100), testUnit)
	testCreationFees = new(big.Int).Mul(big.NewInt(1), testUnit)
)

type mintTestEnv struct {
	deployer *Deployer
	backend  *ethsimulated.Backend
	client   ethsimulated.Client
	auth     *bind.TransactOpts
	erc20    common.Address
	token    *collateraltoken.CollateralToken
	fees     common.Address
	glint    *bindings.Glintdough
}

// newMintTestEnv deploys a collateral ERC-20 with supply * 10^6 units, deploys
// GlintDough and registers one voucher type backed by the ERC-20.
func newMintTestEnv(t *testing.T, supply int64) *mintTestEnv {
	t.Helper()

	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	auth, err := bind.NewKeyedTransactorWithChainID(key, big.NewInt(1337))
	if err != nil {
		t.Fatalf("NewKeyedTransactorWithChainID: %v", err)
	}
	backend := ethsimulated.NewBackend(types.GenesisAlloc{
		auth.From: {Balance: new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil)},
	})
	t.Cleanup(func() { _ = backend.Close() })
	client := backend.Client()

	erc20, tx, token, err := collateraltoken.DeployCollateralToken(auth, client, "Mock USD", "USDC", 6, new(big.Int).Mul(big.NewInt(supply), testUnit))
	if err != nil {
		t.Fatalf("deploy collateral token: %v", err)
	}
	backend.Commit()
	if err := requireSuccess(t, client, tx, "deploy collateral token"); err != nil {
		t.Fatal(err)
	}

	fees := common.HexToAddress("0x00000000000000000000000000000000000000f1")
	d := &Deployer{
		Transact: auth,
		Client:   client,
		Constructor: DeployConstructor{
			URI:                    "ipfs://glintdough",
			FeesDistinationAddress: fees,
		},
		Commit: func() error { backend.Commit(); return nil },
	}
	_, deployTx, err := d.Depolyed()
	if err != nil {
		t.Fatalf("Depolyed: %v", err)
	}
	backend.Commit()
	if err := requireSuccess(t, client, deployTx, "deploy GlintDough"); err != nil {
		t.Fatal(err)
	}

	glint, err := bindings.NewGlintdough(d.Glint.Address(), client)
	if err != nil {
		t.Fatalf("NewGlintdough: %v", err)
	}
	if err := d.AddCollateralToken("USDC", erc20, "USDC", 6); err != nil {
		t.Fatalf("AddCollateralToken: %v", err)
	}
	return &mintTestEnv{
		deployer: d,
		backend:  backend,
		client:   client,
		auth:     auth,
		erc20:    erc20,
		token:    token,
		fees:     fees,
		glint:    glint,
	}
}

func requireSuccess(t *testing.T, client ethsimulated.Client, tx *types.Transaction, stage string) error {
	t.Helper()
	receipt, err := client.TransactionReceipt(context.Background(), tx.Hash())
	if err != nil {
		return err
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		t.Fatalf("%s: receipt status = %d, want successful", stage, receipt.Status)
	}
	return nil
}

func erc20Balance(t *testing.T, env *mintTestEnv, owner common.Address) *big.Int {
	t.Helper()
	bal, err := env.token.BalanceOf(nil, owner)
	if err != nil {
		t.Fatalf("balanceOf(%s): %v", owner, err)
	}
	return bal
}

func erc20Allowance(t *testing.T, env *mintTestEnv, owner, spender common.Address) *big.Int {
	t.Helper()
	allowance, err := env.token.Allowance(nil, owner, spender)
	if err != nil {
		t.Fatalf("allowance(%s,%s): %v", owner, spender, err)
	}
	return allowance
}

func TestDeployerAddCollateralToken(t *testing.T) {
	env := newMintTestEnv(t, 1000)
	callOpts := &bind.CallOpts{Context: context.Background()}

	if env.deployer.TokenID.Cmp(big.NewInt(1)) != 0 {
		t.Fatalf("TokenID = %s, want 1", env.deployer.TokenID)
	}
	token, err := env.glint.GetToken(callOpts, "USDC")
	if err != nil {
		t.Fatalf("GetToken: %v", err)
	}
	if token.SmartContract != env.erc20 || token.Symbol != "USDC" || token.Decimals != 6 || !token.IsActive {
		t.Errorf("GetToken = %+v", token)
	}
	nextID, err := env.glint.NextTokenId(callOpts)
	if err != nil {
		t.Fatalf("NextTokenId: %v", err)
	}
	if nextID.Cmp(big.NewInt(2)) != 0 {
		t.Fatalf("NextTokenId = %s, want 2", nextID)
	}
	v, err := env.glint.Vouchers(callOpts, big.NewInt(1))
	if err != nil {
		t.Fatalf("Vouchers(1): %v", err)
	}
	if v.Token != "USDC" || v.Denomination.Cmp(testDenomination) != 0 || v.CreationFees.Cmp(testCreationFees) != 0 || !v.IsActive {
		t.Errorf("Vouchers(1) = %+v", v)
	}
}

func TestDeployerMint(t *testing.T) {
	env := newMintTestEnv(t, 2000)
	recipients := []common.Address{
		common.HexToAddress("0x00000000000000000000000000000000000000a1"),
		common.HexToAddress("0x00000000000000000000000000000000000000a2"),
		common.HexToAddress("0x00000000000000000000000000000000000000a3"),
	}

	if err := env.deployer.Mint(big.NewInt(2), recipients); err != nil {
		t.Fatalf("Mint: %v", err)
	}

	callOpts := &bind.CallOpts{Context: context.Background()}
	glintAddr := env.deployer.Glint.Address()

	role, err := env.glint.MINTERROLE(callOpts)
	if err != nil {
		t.Fatalf("MINTERROLE: %v", err)
	}
	hasRole, err := env.glint.HasRole(callOpts, role, env.auth.From)
	if err != nil {
		t.Fatalf("HasRole: %v", err)
	}
	if !hasRole {
		t.Error("minter role was not granted")
	}

	// (100 denomination + 1 fee) * 2 quantity * 3 recipients = 606 (in 10^6 units).
	locked := new(big.Int).Mul(testDenomination, big.NewInt(6))
	fees := new(big.Int).Mul(testCreationFees, big.NewInt(6))
	spent := new(big.Int).Add(locked, fees)
	for _, to := range recipients {
		bal, err := env.glint.BalanceOf(callOpts, to, big.NewInt(1))
		if err != nil {
			t.Fatalf("BalanceOf(%s,1): %v", to, err)
		}
		if bal.Cmp(big.NewInt(2)) != 0 {
			t.Errorf("BalanceOf(%s,1) = %s, want 2", to, bal)
		}
	}
	if got := erc20Balance(t, env, glintAddr); got.Cmp(locked) != 0 {
		t.Errorf("vault collateral = %s, want %s", got, locked)
	}
	if got := erc20Balance(t, env, env.fees); got.Cmp(fees) != 0 {
		t.Errorf("fees balance = %s, want %s", got, fees)
	}
	wantMinter := new(big.Int).Sub(new(big.Int).Mul(big.NewInt(2000), testUnit), spent)
	if got := erc20Balance(t, env, env.auth.From); got.Cmp(wantMinter) != 0 {
		t.Errorf("minter balance = %s, want %s", got, wantMinter)
	}
	if got := erc20Allowance(t, env, env.auth.From, glintAddr); got.Sign() != 0 {
		t.Errorf("remaining allowance = %s, want 0", got)
	}

	// Calling Mint again must reuse the existing minter role and approve again.
	if err := env.deployer.Mint(big.NewInt(2), recipients); err != nil {
		t.Fatalf("second Mint: %v", err)
	}
	for _, to := range recipients {
		bal, err := env.glint.BalanceOf(callOpts, to, big.NewInt(1))
		if err != nil {
			t.Fatalf("BalanceOf(%s,1): %v", to, err)
		}
		if bal.Cmp(big.NewInt(4)) != 0 {
			t.Errorf("BalanceOf(%s,1) after second Mint = %s, want 4", to, bal)
		}
	}
	wantFees := new(big.Int).Mul(fees, big.NewInt(2))
	if got := erc20Balance(t, env, env.fees); got.Cmp(wantFees) != 0 {
		t.Errorf("fees balance after second Mint = %s, want %s", got, wantFees)
	}
}

func TestDeployerMintReverted(t *testing.T) {
	env := newMintTestEnv(t, 50) // not enough collateral for denomination 100 + fee 1
	to := common.HexToAddress("0x00000000000000000000000000000000000000a1")
	err := env.deployer.Mint(big.NewInt(1), []common.Address{to})
	if err == nil || !strings.Contains(err.Error(), "reverted") {
		t.Fatalf("Mint error = %v, want reverted", err)
	}
}

func TestDeployerMintValidation(t *testing.T) {
	env := newMintTestEnv(t, 1000)
	to := common.HexToAddress("0x00000000000000000000000000000000000000a1")

	cases := []struct {
		name       string
		quantity   *big.Int
		recipients []common.Address
		mutate     func(*Deployer)
	}{
		{"nil plugin", big.NewInt(1), []common.Address{to}, func(d *Deployer) { d.Glint = nil; d.GlintLowLevel = nil }},
		{"nil client", big.NewInt(1), []common.Address{to}, func(d *Deployer) { d.Client = nil; d.GlintLowLevel = nil }},
		{"nil transactor", big.NewInt(1), []common.Address{to}, func(d *Deployer) { d.Transact = nil }},
		{"no From", big.NewInt(1), []common.Address{to}, func(d *Deployer) { d.Transact = &bind.TransactOpts{} }},
		{"nil token id", big.NewInt(1), []common.Address{to}, func(d *Deployer) { d.TokenID = nil }},
		{"nil quantity", nil, []common.Address{to}, nil},
		{"zero quantity", big.NewInt(0), []common.Address{to}, nil},
		{"no recipients", big.NewInt(1), nil, nil},
		{"zero recipient", big.NewInt(1), []common.Address{{}}, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := env.deployer
			d := &Deployer{
				Glint:           src.Glint,
				TokenID:         src.TokenID,
				Transact:        src.Transact,
				Client:          src.Client,
				Constructor:     src.Constructor,
				GlintLowLevel:   src.GlintLowLevel,
				Commit:          src.Commit,
				collateralToken: src.collateralToken,
				denomination:    src.denomination,
				creationFees:    src.creationFees,
			}
			if tc.mutate != nil {
				tc.mutate(d)
			}
			if err := d.Mint(tc.quantity, tc.recipients); err == nil {
				t.Fatal("Mint returned nil error")
			}
		})
	}
}

// simulated.New drives the Deployer through the shared simulated core without
// a pre-set Commit hook; it installs one via SetCommit.
func TestDeployerWithSimulatedCore(t *testing.T) {
	wallet, err := simulated.DefaultWallets(3)()
	if err != nil {
		t.Fatalf("DefaultWallets: %v", err)
	}
	d := &Deployer{
		Constructor: DeployConstructor{URI: "ipfs://glintdough"},
	}
	client, backend, p := simulated.New(context.Background(), &simulated.Config{
		Log:     t,
		Flavour: d,
		Wallets: func() (*simulated.Wallets, error) { return wallet, nil },
	})
	defer func() { _ = backend.Close() }()

	if p.Address() != d.Glint.Address() {
		t.Fatalf("plugin address = %s, want %s", p.Address(), d.Glint.Address())
	}
	glint, err := bindings.NewGlintdough(p.Address(), client)
	if err != nil {
		t.Fatalf("NewGlintdough: %v", err)
	}
	callOpts := &bind.CallOpts{Context: context.Background()}
	for _, addr := range wallet.Addresses() {
		bal, err := glint.BalanceOf(callOpts, addr, d.TokenID)
		if err != nil {
			t.Fatalf("BalanceOf(%s): %v", addr, err)
		}
		if bal.Cmp(big.NewInt(5)) != 0 {
			t.Errorf("BalanceOf(%s) = %s, want 5", addr, bal)
		}
	}
}
