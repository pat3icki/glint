package collateraltoken

import (
	"math/big"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

func CreateToken(auth *bind.TransactOpts, backend bind.ContractBackend) (common.Address, *types.Transaction, *CollateralToken, error) {
	big, _ := new(big.Int).SetString("100000000000000", 10)
	return DeployCollateralToken(
		auth,
		backend,
		"Glint USD",
		"GUSD",
		2,
		big)
}
