// SPDX-License-Identifier: MIT

package collateraltoken

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient/simulated"
)

func TestDeployCollateralToken(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	auth, err := bind.NewKeyedTransactorWithChainID(key, big.NewInt(1337))
	if err != nil {
		t.Fatalf("NewKeyedTransactorWithChainID: %v", err)
	}
	backend := simulated.NewBackend(types.GenesisAlloc{
		auth.From: {Balance: new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil)},
	})
	t.Cleanup(func() { _ = backend.Close() })
	client := backend.Client()

	supply := big.NewInt(10_000_000)
	address, deployTx, token, err := DeployCollateralToken(
		auth, client, "USD Coin", "USDC", 6, supply,
	)
	if err != nil {
		t.Fatalf("DeployCollateralToken: %v", err)
	}
	backend.Commit()
	receipt, err := client.TransactionReceipt(context.Background(), deployTx.Hash())
	if err != nil {
		t.Fatalf("TransactionReceipt: %v", err)
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		t.Fatalf("deploy receipt status = %d, want successful", receipt.Status)
	}
	if address == (common.Address{}) {
		t.Fatal("deploy returned zero address")
	}

	opts := &bind.CallOpts{Context: context.Background()}
	if got, err := token.Name(opts); err != nil || got != "USD Coin" {
		t.Errorf("Name = %q, %v; want USD Coin", got, err)
	}
	if got, err := token.Symbol(opts); err != nil || got != "USDC" {
		t.Errorf("Symbol = %q, %v; want USDC", got, err)
	}
	if got, err := token.Decimals(opts); err != nil || got != 6 {
		t.Errorf("Decimals = %d, %v; want 6", got, err)
	}
	if got, err := token.TotalSupply(opts); err != nil || got.Cmp(supply) != 0 {
		t.Errorf("TotalSupply = %v, %v; want %s", got, err, supply)
	}
	if got, err := token.BalanceOf(opts, auth.From); err != nil || got.Cmp(supply) != 0 {
		t.Errorf("BalanceOf(deployer) = %v, %v; want %s", got, err, supply)
	}

	spender := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	approveTx, err := token.Approve(auth, spender, big.NewInt(500))
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	backend.Commit()
	receipt, err = client.TransactionReceipt(context.Background(), approveTx.Hash())
	if err != nil {
		t.Fatalf("TransactionReceipt: %v", err)
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		t.Fatalf("approve receipt status = %d, want successful", receipt.Status)
	}
	if got, err := token.Allowance(opts, auth.From, spender); err != nil || got.Cmp(big.NewInt(500)) != 0 {
		t.Errorf("Allowance = %v, %v; want 500", got, err)
	}
}
