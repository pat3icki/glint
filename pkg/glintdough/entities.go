// SPDX-License-Identifier: MIT

package glintdough

import "github.com/pat3icki/glint/pkg/blockchain"

// entityTypes returns the 8 derived-state entity types for GlintDough.
func (p *GlintDoughPlugin) entityTypesLocked() []blockchain.EntityType {
	return []blockchain.EntityType{
		{
			Name:          "collateral_token",
			Description:   "ERC-20 collateral token registered via addCollateralToken.",
			StateSchema:   p.schemaLocked("entity_collateral_token"),
			SchemaVersion: 1,
		},
		{
			Name:          "voucher",
			Description:   "ERC-1155 voucher type (gift card denomination) added via addVoucher.",
			StateSchema:   p.schemaLocked("entity_voucher"),
			SchemaVersion: 1,
		},
		{
			Name:          "voucher_balance",
			Description:   "Per-holder ERC-1155 balance derived from TransferSingle/TransferBatch — the sole source of truth for balances.",
			StateSchema:   p.schemaLocked("entity_voucher_balance"),
			SchemaVersion: 1,
		},
		{
			Name:          "role_assignment",
			Description:   "AccessControl role membership (DEFAULT_ADMIN_ROLE / MINTER_ROLE) derived from RoleGranted/RoleRevoked.",
			StateSchema:   p.schemaLocked("entity_role_assignment"),
			SchemaVersion: 1,
		},
		{
			Name:          "contract_status",
			Description:   "Singleton entity tracking whether the contract is currently paused.",
			StateSchema:   p.schemaLocked("entity_contract_status"),
			SchemaVersion: 1,
		},
		{
			Name:          "contract_config",
			Description:   "Singleton entity tracking nextTokenId and feesAddress.",
			StateSchema:   p.schemaLocked("entity_contract_config"),
			SchemaVersion: 1,
		},
		{
			Name:          "physical_card",
			Description:   "Physical gift card registered via PhysicalCardRegistered event.",
			StateSchema:   p.schemaLocked("entity_physical_card"),
			SchemaVersion: 1,
		},
		{
			Name:          "uri",
			Description:   "ERC-1155 metadata URI per token ID from the URI event.",
			StateSchema:   p.schemaLocked("entity_uri"),
			SchemaVersion: 1,
		},
	}
}
