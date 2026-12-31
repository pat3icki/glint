package simulated

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"math/big"

	"github.com/google/uuid"
	"github.com/pat3icki/glint/flavours/simulated/collateraltoken"
	"github.com/pat3icki/glint/pkg/blockchain"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/eth/ethconfig"
	"github.com/ethereum/go-ethereum/ethclient/simulated"
	"github.com/ethereum/go-ethereum/node"
)

type Wallets struct {
	ChainID     *big.Int
	Amount      *big.Int
	PrivateKeys []*ecdsa.PrivateKey
}

// DefaultWallets generates 10 Ethereum wallets.
//
// Total amount = 1000000000 * 10 = 10^10 (i.e. 10^9 per wallet, 10 wallets).
// ChainID defaults to 1 (Ethereum mainnet); use 1337 / 31337 for local dev.
func DefaultWallets(o ...uint) func() (*Wallets, error) {
	var numWallets = 10
	var baseAmount = 1000000000 // per-wallet amount
	if len(o) > 0 && o[0] != 0 {
		numWallets = int(o[0])
	}
	if len(o) > 1 && o[1] != 0 {
		baseAmount = int(o[1])
	}

	return func() (*Wallets, error) {
		keys := make([]*ecdsa.PrivateKey, numWallets)
		var err error
		for i := 0; i < numWallets; i++ {
			// crypto.GenerateKey() internally uses ecdsa.GenerateKey(crypto.S256(), rand.Reader),
			// where S256() is the secp256k1 curve — the curve Ethereum uses.
			key, err := crypto.GenerateKey()
			if err != nil {
				return nil, fmt.Errorf("failed to generate wallet %d: %w", i, err)
			}
			keys[i] = key
		}

		// 10^9 * 10 = 10^10 (total across the 10 wallets)
		totalAmount := new(big.Int).Mul(big.NewInt(int64(baseAmount)), big.NewInt(int64(numWallets)))

		return &Wallets{
			ChainID:     big.NewInt(1), // Ethereum mainnet
			Amount:      totalAmount,   // 10^10
			PrivateKeys: keys,
		}, err
	}
}

// Address returns the address of wallet id, matching NewTransactor(id).
// Wallet 0 is the deployer/admin account used by simulated.New.
func (w *Wallets) Address(id int) common.Address {
	if id < 0 || id >= len(w.PrivateKeys) {
		panic(fmt.Sprintf("glint/simulated: wallet index %d out of range [0,%d)", id, len(w.PrivateKeys)))
	}
	return crypto.PubkeyToAddress(w.PrivateKeys[id].PublicKey)
}

// Addresses returns the address of every wallet, in PrivateKeys order.
func (w *Wallets) Addresses() []common.Address {
	addresses := make([]common.Address, len(w.PrivateKeys))
	for i, key := range w.PrivateKeys {
		addresses[i] = crypto.PubkeyToAddress(key.PublicKey)
	}
	return addresses
}

func (w *Wallets) NewTransactor(id int) (*bind.TransactOpts, error) {
	auth, err := bind.NewKeyedTransactorWithChainID(w.PrivateKeys[id], w.ChainID)
	if err != nil {
		return nil, err
	}
	return auth, nil

}

func (w *Wallets) GenesisAlloc() types.GenesisAlloc {
	alloc := make(types.GenesisAlloc, len(w.PrivateKeys))

	for _, value := range w.PrivateKeys {
		addr := crypto.PubkeyToAddress(value.PublicKey)
		alloc[addr] = types.Account{
			Balance: w.Amount,
		}

	}
	return alloc
}

// Failer describes anything that can abort execution on failure.
// *testing.T implements this automatically without importing "testing".
type Failer interface {
	Fatal(args ...any)
	Fatalf(format string, args ...any)
}

type Flavour interface {
	Mint(quantity *big.Int, recipients []common.Address) error
	SetClient(bind.ContractBackend)
	AddCollateralToken(key string, addr common.Address, symbol string, decimals uint8) error
	SetTransactOpts(*bind.TransactOpts)
	Depolyed() (blockchain.Plugin, *types.Transaction, error)
}

// Committer is an optional interface for flavours that issue dependent
// transactions and need them mined before the next call reads chain state.
type Committer interface {
	SetCommit(func() error)
}

type Config struct {
	Log     Failer
	Flavour Flavour
	Wallets func() (*Wallets, error)
}

func New(ctx context.Context, cfg *Config, options ...func(nodeConf *node.Config, ethConf *ethconfig.Config)) (simulated.Client, *simulated.Backend, blockchain.Plugin) {
	f := cfg.Log
	w, err := cfg.Wallets()
	if err != nil {
		f.Fatal(err)
	}
	flavour := cfg.Flavour

	// simulated.NewBackend always uses chain ID 1337.
	w.ChainID = big.NewInt(1337)
	transact, err := w.NewTransactor(0)
	if err != nil {
		f.Fatalf("NewKeyedTransactorWithChainID: %v", err)
	}
	transact.Context = ctx
	alloc := w.GenesisAlloc()
	// DefaultWallets funds accounts with 10^9 wei, which is too little for gas
	// estimation on a simulated chain (feeCap × contract deployment gas).
	fund := new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil)
	for addr := range alloc {
		alloc[addr] = types.Account{Balance: fund}
	}

	backend := simulated.NewBackend(alloc, options...)
	client := backend.Client()

	flavour.SetClient(client)
	flavour.SetTransactOpts(transact)
	if c, ok := flavour.(Committer); ok {
		c.SetCommit(func() error { backend.Commit(); return nil })
	}
	p, tx, err := flavour.Depolyed()
	if err != nil {
		f.Fatalf("Deploy: %v", err)
	}
	backend.Commit()

	receipt, err := client.TransactionReceipt(context.Background(), tx.Hash())
	if err != nil {
		f.Fatalf("TransactionReceipt: %v", err)
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		f.Fatalf("deploy receipt status = %d, want successful", receipt.Status)
	}
	if p.Address() != receipt.ContractAddress {
		f.Fatalf("plugin address = %s, want %s", p.Address(), receipt.ContractAddress)
	}
	p.SetContractID(uuid.New())

	// CollateralToken
	cTokenAddr, cTokenTx, token, err := collateraltoken.CreateToken(transact, client)
	if err != nil {
		f.Fatalf("Token Deploy: %v", err)
	}
	backend.Commit()

	receipt, err = client.TransactionReceipt(context.Background(), cTokenTx.Hash())
	if err != nil {
		f.Fatalf("TransactionReceipt: %v", err)
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		f.Fatalf("deploy receipt status = %d, want successful", receipt.Status)
	}
	if cTokenAddr != receipt.ContractAddress {
		f.Fatalf("collateral token address = %s, want %s", cTokenAddr, receipt.ContractAddress)
	}

	sym, err := token.Symbol(&bind.CallOpts{})
	if err != nil {
		f.Fatal(err)
	}
	decimals, err := token.Decimals(&bind.CallOpts{})
	if err != nil {
		f.Fatal(err)
	}
	err = flavour.AddCollateralToken("glint_usd", cTokenAddr, sym, decimals)
	if err != nil {
		f.Fatal(err)
	}
	backend.Commit()

	err = flavour.Mint(new(big.Int).SetInt64(5), w.Addresses())
	if err != nil {
		f.Fatal(err)
	}
	backend.Commit()

	return client, backend, p
}
