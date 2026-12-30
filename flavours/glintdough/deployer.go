// SPDX-License-Identifier: MIT

package glintdough

import (
	"fmt"
	"math/big"
	"strings"
	"sync"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	bindings "github.com/pat3icki/glint/contract/out/bindings-go/glintdough"
	"github.com/pat3icki/glint/pkg/blockchain"
)

type DeployConstructor struct {
	URI                    string
	FeesDistinationAddress common.Address
}

var erc20ABI = mustDeployerABI(`[
	{"name":"allowance","type":"function","stateMutability":"view",
	 "inputs":[{"name":"owner","type":"address"},{"name":"spender","type":"address"}],
	 "outputs":[{"name":"","type":"uint256"}]},
	{"name":"approve","type":"function","stateMutability":"nonpayable",
	 "inputs":[{"name":"spender","type":"address"},{"name":"amount","type":"uint256"}],
	 "outputs":[{"name":"","type":"bool"}]}
]`)

func mustDeployerABI(raw string) abi.ABI {
	a, err := abi.JSON(strings.NewReader(raw))
	if err != nil {
		panic(err)
	}
	return a
}

type Deployer struct {
	mu            sync.RWMutex
	Glint         *GlintDoughPlugin
	TokenID       *big.Int
	Transact      *bind.TransactOpts
	Client        bind.ContractBackend
	Constructor   DeployConstructor
	GlintLowLevel *bindings.Glintdough

	// Commit, when set, is called between transactions so simulated backends
	// mine each one before the next call reads chain state.
	Commit func() error

	collateralToken common.Address
	denomination    *big.Int
	creationFees    *big.Int
}

// Mint prepares the GlintDough contract (MINTER_ROLE and ERC-20 allowance) and
// mints quantity vouchers of TokenID to each recipient.
func (d *Deployer) Mint(quantity *big.Int, recipients []common.Address) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := d.ensureLowLevel(); err != nil {
		return err
	}
	if d.Transact == nil || d.Transact.From == (common.Address{}) {
		return fmt.Errorf("glintdough: mint: transactor not set")
	}
	if d.TokenID == nil || d.TokenID.Sign() <= 0 {
		return fmt.Errorf("glintdough: mint: token id not set")
	}
	if quantity == nil || quantity.Sign() <= 0 {
		return fmt.Errorf("glintdough: mint: quantity must be positive")
	}
	if len(recipients) == 0 {
		return fmt.Errorf("glintdough: mint: no recipients")
	}
	for _, addr := range recipients {
		if addr == (common.Address{}) {
			return fmt.Errorf("glintdough: mint: zero recipient address")
		}
	}

	role, err := d.GlintLowLevel.MINTERROLE(nil)
	if err != nil {
		return err
	}
	hasRole, err := d.GlintLowLevel.HasRole(nil, role, d.Transact.From)
	if err != nil {
		return err
	}
	if !hasRole {
		if _, err := d.GlintLowLevel.GrantMinterRole(d.Transact, d.Transact.From); err != nil {
			return err
		}
		if err := d.commit(); err != nil {
			return err
		}
	}

	if d.collateralToken != (common.Address{}) && d.denomination != nil {
		perVoucher := new(big.Int).Add(d.denomination, d.creationFeesOrZero())
		needed := new(big.Int).Mul(perVoucher, quantity)
		needed.Mul(needed, big.NewInt(int64(len(recipients))))

		token := bind.NewBoundContract(d.collateralToken, erc20ABI, d.Client, d.Client, d.Client)
		var out []any
		if err := token.Call(nil, &out, "allowance", d.Transact.From, d.Glint.Address()); err != nil {
			return err
		}
		allowance := out[0].(*big.Int)
		if allowance.Cmp(needed) < 0 {
			if _, err := token.Transact(d.Transact, "approve", d.Glint.Address(), needed); err != nil {
				return fmt.Errorf("glintdough: approve %s collateral: %w", needed, err)
			}
			if err := d.commit(); err != nil {
				return err
			}
		}
	}

	for _, addr := range recipients {
		if _, err := d.GlintLowLevel.Mint(d.Transact, d.TokenID, quantity, addr, nil); err != nil {
			return fmt.Errorf("glintdough: mint %d vouchers to %s: %w", quantity, addr, err)
		}
		if err := d.commit(); err != nil {
			return err
		}
	}
	return nil
}

func (d *Deployer) creationFeesOrZero() *big.Int {
	if d.creationFees == nil {
		return big.NewInt(0)
	}
	return d.creationFees
}

func (d *Deployer) commit() error {
	if d.Commit == nil {
		return nil
	}
	return d.Commit()
}

func (d *Deployer) SetClient(client bind.ContractBackend) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.Client = client
}

// SetCommit installs a callback used to mine pending transactions on simulated
// backends; nil disables it.
func (d *Deployer) SetCommit(commit func() error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.Commit = commit
}

func (d *Deployer) SetTransactOpts(tx *bind.TransactOpts) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.Transact = tx
}

// AddCollateralToken registers key as an ERC-20 collateral token and creates a
// voucher type backed by it. The new voucher's token id is stored in TokenID.
func (d *Deployer) AddCollateralToken(key string, addr common.Address, symbol string, decimals uint8) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if key == "" || addr == (common.Address{}) {
		return fmt.Errorf("glintdough: add collateral token: key and address are required")
	}
	if err := d.ensureLowLevel(); err != nil {
		return err
	}
	if d.Transact == nil || d.Transact.From == (common.Address{}) {
		return fmt.Errorf("glintdough: add collateral token: transactor not set")
	}

	exists, err := d.GlintLowLevel.Exists(nil, key)
	if err != nil {
		return err
	}
	existsByAddr, err := d.GlintLowLevel.ExistsByAddress(nil, addr)
	if err != nil {
		return err
	}
	if !exists && !existsByAddr {
		if _, err := d.GlintLowLevel.AddCollateralToken(d.Transact, key, addr, symbol, decimals); err != nil {
			return err
		}
		if err := d.commit(); err != nil {
			return err
		}
	}

	// Scale values into the token's smallest unit (e.g. 10^6 for USDC).
	unit := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	denomination := new(big.Int).Mul(big.NewInt(100), unit)
	creationFees := new(big.Int).Mul(big.NewInt(1), unit)

	nextID, err := d.GlintLowLevel.NextTokenId(nil)
	if err != nil {
		return err
	}
	if _, err := d.GlintLowLevel.AddVoucher(d.Transact, key, denomination, creationFees, "Glint Simulation", "Glint", "Testing Ground"); err != nil {
		return err
	}
	if err := d.commit(); err != nil {
		return err
	}

	d.TokenID = nextID
	d.collateralToken = addr
	d.denomination = denomination
	d.creationFees = creationFees
	return nil
}

func (d *Deployer) ensureLowLevel() error {
	if d.GlintLowLevel != nil {
		return nil
	}
	if d.Glint == nil {
		return fmt.Errorf("glintdough: plugin not deployed")
	}
	if d.Client == nil {
		return fmt.Errorf("glintdough: client not set")
	}
	lw, err := bindings.NewGlintdough(d.Glint.Address(), d.Client)
	if err != nil {
		return err
	}
	d.GlintLowLevel = lw
	return nil
}

func (d *Deployer) Depolyed() (blockchain.Plugin, *types.Transaction, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.Constructor.FeesDistinationAddress == (common.Address{}) && d.Transact != nil && d.Transact.From != (common.Address{}) {
		d.Constructor.FeesDistinationAddress = d.Transact.From
	}
	glint, tx, err := Deploy(d.Transact, d.Client, d.Constructor)
	if err != nil {
		return nil, nil, err
	}
	d.Glint = glint
	d.GlintLowLevel, err = bindings.NewGlintdough(glint.Address(), d.Client)
	if err != nil {
		return nil, nil, err
	}
	return blockchain.Plugin(glint), tx, nil
}

func Deploy(auth *bind.TransactOpts, client bind.ContractBackend, constructor DeployConstructor) (*GlintDoughPlugin, *types.Transaction, error) {
	address, transact, _, err := bindings.DeployGlintdough(auth, client, constructor.URI, constructor.FeesDistinationAddress)
	if err != nil {
		return nil, nil, err
	}
	glint_p := New(nil)
	glint_p.SetAddress(address)
	return glint_p, transact, nil
}
