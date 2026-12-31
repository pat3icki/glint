// SPDX-License-Identifier: MIT

package glintdough_test

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"

	bindings "github.com/pat3icki/glint/contract/out/bindings-go/glintdough"
	"github.com/pat3icki/glint/tests"
)

func TestLiveDeployFixture(t *testing.T) {
	if !tests.Enabled() {
		t.Skip("GLINT_LIVE is not set; skipping live PostgreSQL/Anvil tests")
	}
	ctx := context.Background()
	f, err := tests.DeployFixture(ctx)
	if err != nil {
		t.Fatalf("DeployFixture: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })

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
}
