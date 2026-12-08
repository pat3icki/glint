// SPDX-License-Identifier: MIT

package glintdough

import "github.com/pat3icki/glint/pkg/blockchain"

// entityTypes returns the 8 derived-state entity types for GlintDough.
// These are projections built by Project; they have no ABI-defined schema,
// so only their names and descriptions are published.
func (p *GlintDoughPlugin) entityTypesLocked() []blockchain.EntityType {
	return []blockchain.EntityType{
		{
			Name:          "collateral_token",
			Description:   "ERC-20 collateral token registered via addCollateralToken.",
			SchemaVersion: 1,
		},
		{
			Name:          "voucher",
			Description:   "ERC-1155 voucher type (gift card denomination) added via addVoucher.",
			SchemaVersion: 1,
		},
		{
			Name:          "voucher_balance",
			Description:   "Per-holder ERC-1155 balance derived from TransferSingle/TransferBatch — the sole source of truth for balances.",
			SchemaVersion: 1,
		},
		{
			Name:          "role_assignment",
			Description:   "AccessControl role membership (DEFAULT_ADMIN_ROLE / MINTER_ROLE) derived from RoleGranted/RoleRevoked.",
			SchemaVersion: 1,
		},
		{
			Name:          "contract_status",
			Description:   "Singleton entity tracking whether the contract is currently paused.",
			SchemaVersion: 1,
		},
		{
			Name:          "contract_config",
			Description:   "Singleton entity tracking nextTokenId and feesAddress.",
			SchemaVersion: 1,
		},
		{
			Name:          "physical_card",
			Description:   "Physical gift card registered via PhysicalCardRegistered event.",
			SchemaVersion: 1,
		},
		{
			Name:          "uri",
			Description:   "ERC-1155 metadata URI per token ID from the URI event.",
			SchemaVersion: 1,
		},
	}
}
