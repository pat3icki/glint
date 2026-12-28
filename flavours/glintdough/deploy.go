package glintdough

import (
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/pat3icki/glint/contract/out/bindings-go/glintdough"
)

type DeployConstructor struct {
	URI                    string
	FeesDistinationAddress common.Address
}

func Deploy(auth *bind.TransactOpts, client *ethclient.Client, constructor DeployConstructor) (*GlintDoughPlugin, *types.Transaction, error) {
	address, transact, _, err := glintdough.DeployGlintdough(auth, client, constructor.URI, constructor.FeesDistinationAddress)
	if err != nil {
		return nil, nil, err
	}
	glint_p := New(nil)
	glint_p.SetAddress(address)
	return glint_p, transact, nil
}
