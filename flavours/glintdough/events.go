// SPDX-License-Identifier: MIT

package glintdough

import "github.com/pat3icki/glint/pkg/blockchain"

// eventTypes returns the full catalogue of events this plugin handles.
// Each entry maps 1-to-1 with an ABI event; topic0 and the Data schema are
// both derived from the parsed ABI so they can never drift from the contract.
func (p *GlintDoughPlugin) eventTypesLocked() []blockchain.EventType {
	return []blockchain.EventType{
		{
			Name:          "TokenAdded",
			Category:      "collateral_token",
			Topic0:        p.topic0Locked("TokenAdded"),
			ABIFragment:   p.abiFragmentLocked("TokenAdded"),
			DataSchema:    p.schemaLocked("TokenAdded"),
			SchemaVersion: 1,
		},
		{
			Name:          "TokenStatusChanged",
			Category:      "collateral_token",
			Topic0:        p.topic0Locked("TokenStatusChanged"),
			ABIFragment:   p.abiFragmentLocked("TokenStatusChanged"),
			DataSchema:    p.schemaLocked("TokenStatusChanged"),
			SchemaVersion: 1,
		},
		{
			Name:          "VoucherAdded",
			Category:      "voucher",
			Topic0:        p.topic0Locked("VoucherAdded"),
			ABIFragment:   p.abiFragmentLocked("VoucherAdded"),
			DataSchema:    p.schemaLocked("VoucherAdded"),
			SchemaVersion: 1,
		},
		{
			Name:          "VoucherToggled",
			Category:      "voucher",
			Topic0:        p.topic0Locked("VoucherToggled"),
			ABIFragment:   p.abiFragmentLocked("VoucherToggled"),
			DataSchema:    p.schemaLocked("VoucherToggled"),
			SchemaVersion: 1,
		},
		{
			Name:          "VoucherMintedSingle",
			Category:      "mint",
			Topic0:        p.topic0Locked("VoucherMintedSingle"),
			ABIFragment:   p.abiFragmentLocked("VoucherMintedSingle"),
			DataSchema:    p.schemaLocked("VoucherMintedSingle"),
			SchemaVersion: 1,
		},
		{
			Name:          "VouchersMintedBatch",
			Category:      "mint",
			Topic0:        p.topic0Locked("VouchersMintedBatch"),
			ABIFragment:   p.abiFragmentLocked("VouchersMintedBatch"),
			DataSchema:    p.schemaLocked("VouchersMintedBatch"),
			SchemaVersion: 1,
		},
		{
			Name:          "VoucherRedeemed",
			Category:      "redeem",
			Topic0:        p.topic0Locked("VoucherRedeemed"),
			ABIFragment:   p.abiFragmentLocked("VoucherRedeemed"),
			DataSchema:    p.schemaLocked("VoucherRedeemed"),
			SchemaVersion: 1,
		},
		{
			Name:          "PhysicalCardRegistered",
			Category:      "physical_card",
			Topic0:        p.topic0Locked("PhysicalCardRegistered"),
			ABIFragment:   p.abiFragmentLocked("PhysicalCardRegistered"),
			DataSchema:    p.schemaLocked("PhysicalCardRegistered"),
			SchemaVersion: 1,
		},
		{
			Name:          "MinterRoleGranted",
			Category:      "role",
			Topic0:        p.topic0Locked("MinterRoleGranted"),
			ABIFragment:   p.abiFragmentLocked("MinterRoleGranted"),
			DataSchema:    p.schemaLocked("MinterRoleGranted"),
			SchemaVersion: 1,
		},
		{
			Name:          "FeesAddressUpdated",
			Category:      "config",
			Topic0:        p.topic0Locked("FeesAddressUpdated"),
			ABIFragment:   p.abiFragmentLocked("FeesAddressUpdated"),
			DataSchema:    p.schemaLocked("FeesAddressUpdated"),
			SchemaVersion: 1,
		},
		{
			Name:          "TransferSingle",
			Category:      "transfer",
			Topic0:        p.topic0Locked("TransferSingle"),
			ABIFragment:   p.abiFragmentLocked("TransferSingle"),
			DataSchema:    p.schemaLocked("TransferSingle"),
			SchemaVersion: 1,
		},
		{
			Name:          "TransferBatch",
			Category:      "transfer",
			Topic0:        p.topic0Locked("TransferBatch"),
			ABIFragment:   p.abiFragmentLocked("TransferBatch"),
			DataSchema:    p.schemaLocked("TransferBatch"),
			SchemaVersion: 1,
		},
		{
			Name:          "RoleGranted",
			Category:      "role",
			Topic0:        p.topic0Locked("RoleGranted"),
			ABIFragment:   p.abiFragmentLocked("RoleGranted"),
			DataSchema:    p.schemaLocked("RoleGranted"),
			SchemaVersion: 1,
		},
		{
			Name:          "RoleRevoked",
			Category:      "role",
			Topic0:        p.topic0Locked("RoleRevoked"),
			ABIFragment:   p.abiFragmentLocked("RoleRevoked"),
			DataSchema:    p.schemaLocked("RoleRevoked"),
			SchemaVersion: 1,
		},
		{
			Name:          "RoleAdminChanged",
			Category:      "role",
			Topic0:        p.topic0Locked("RoleAdminChanged"),
			ABIFragment:   p.abiFragmentLocked("RoleAdminChanged"),
			DataSchema:    p.schemaLocked("RoleAdminChanged"),
			SchemaVersion: 1,
		},
		{
			Name:          "Paused",
			Category:      "status",
			Topic0:        p.topic0Locked("Paused"),
			ABIFragment:   p.abiFragmentLocked("Paused"),
			DataSchema:    p.schemaLocked("Paused"),
			SchemaVersion: 1,
		},
		{
			Name:          "Unpaused",
			Category:      "status",
			Topic0:        p.topic0Locked("Unpaused"),
			ABIFragment:   p.abiFragmentLocked("Unpaused"),
			DataSchema:    p.schemaLocked("Unpaused"),
			SchemaVersion: 1,
		},
		{
			Name:          "URI",
			Category:      "uri",
			Topic0:        p.topic0Locked("URI"),
			ABIFragment:   p.abiFragmentLocked("URI"),
			DataSchema:    p.schemaLocked("URI"),
			SchemaVersion: 1,
		},
	}
}
