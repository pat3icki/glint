// SPDX-License-Identifier: MIT

package simulated

import (
	"github.com/ethereum/go-ethereum/common"

	"github.com/pat3icki/glint/flavours/simulated/collateraltoken"
)

// CollateralToken describes a real OpenZeppelin ERC-20 collateral token on a
// simulated chain together with its GlintDough registry metadata.
type Token struct {
	Key      string // collateral token registry key
	Symbol   string
	Decimals uint8
	Address  common.Address
	Contract *collateraltoken.CollateralToken
}
