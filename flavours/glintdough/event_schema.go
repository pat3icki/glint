// SPDX-License-Identifier: MIT

package glintdough

import (
	"encoding/json"

	"github.com/ethereum/go-ethereum/accounts/abi"

	"github.com/pat3icki/glint/pkg/abischema"
)

const flavourName = "glintdough"

// eventSchemaOverrides carries the human-written descriptions that used to
// live in the individual event_*.json files. Keys are ABI event and input
// names; abischema generates the rest from the contract ABI.
var eventSchemaOverrides = map[string]abischema.EventOverride{
	"FeesAddressUpdated": {
		Properties: map[string]string{
			"feesAddress": "New fees address (indexed)",
		},
	},
	"PhysicalCardRegistered": {
		Properties: map[string]string{
			"serialHash": "keccak256(serial) (indexed)",
		},
	},
	"RoleGranted": {
		Properties: map[string]string{
			"role":    "Role bytes32 (indexed)",
			"account": "Account address (indexed)",
			"sender":  "Sender address (indexed)",
		},
	},
	"TokenAdded": {
		Properties: map[string]string{
			"key":           "Collateral token string key (indexed, recovered from topic)",
			"smartContract": "ERC-20 contract address (indexed)",
		},
	},
	"TokenStatusChanged": {
		Properties: map[string]string{
			"key": "Collateral token string key (indexed)",
		},
	},
	"TransferBatch": {
		Properties: map[string]string{
			"operator": "Operator address (indexed)",
			"from":     "Sender address (indexed); 0x000...000 for mint",
			"to":       "Recipient address (indexed); 0x000...000 for burn",
			"ids":      "ERC-1155 token IDs (uint256[] as decimal strings)",
			"values":   "Amounts transferred (uint256[] as decimal strings)",
		},
	},
	"TransferSingle": {
		Properties: map[string]string{
			"operator": "Operator address (indexed)",
			"from":     "Sender address (indexed); 0x000...000 for mint",
			"to":       "Recipient address (indexed); 0x000...000 for burn",
			"id":       "ERC-1155 token ID (uint256 as decimal string)",
			"value":    "Amount transferred (uint256 as decimal string)",
		},
	},
	"URI": {
		Properties: map[string]string{
			"value": "Metadata URI string",
			"id":    "ERC-1155 token ID (indexed, as decimal string)",
		},
	},
	"VoucherAdded": {
		Properties: map[string]string{
			"tokenId":      "ERC-1155 token ID (indexed, as decimal string)",
			"token":        "Collateral token address (indexed)",
			"denomination": "Collateral amount per voucher (uint256 as decimal string)",
		},
	},
	"VoucherMintedSingle": {
		Properties: map[string]string{
			"minter":   "Minter address (indexed)",
			"tokenId":  "ERC-1155 token ID (indexed, as decimal string)",
			"quantity": "Number of vouchers minted (uint256 as decimal string)",
			"to":       "Recipient address (indexed)",
		},
	},
	"VoucherRedeemed": {
		Properties: map[string]string{
			"tokenId":  "ERC-1155 token ID (indexed, as decimal string)",
			"redeemer": "Redeemer address (indexed)",
			"to":       "Collateral recipient address",
			"quantity": "Number of vouchers redeemed (uint256 as decimal string)",
		},
	},
	"VoucherToggled": {
		Properties: map[string]string{
			"tokenId": "ERC-1155 token ID (indexed, as decimal string)",
		},
	},
	"VouchersMintedBatch": {
		Properties: map[string]string{
			"minter":     "Minter address (indexed)",
			"tokenIds":   "ERC-1155 token IDs (uint256[] as decimal strings)",
			"quantities": "Quantities (uint256[] as decimal strings)",
			"to":         "Recipient address (indexed)",
		},
	},
}

// GenerateEventSchema builds the Data JSON Schemas for every event in a and
// returns them keyed by ABI event name.
func GenerateEventSchema(a *abi.ABI) (map[string]json.RawMessage, error) {
	return abischema.Generate(a, abischema.EventType, abischema.Options{
		FlavourName:   flavourName,
		SchemaVersion: 1,
		Overrides:     eventSchemaOverrides,
	})
}

// GenerateMethodSchema builds the call-parameter schemas for every method in a
// and returns them keyed by ABI method name. These describe the params
// accepted by blockchain.Registry.Call.
func GenerateMethodSchema(a *abi.ABI) (map[string]json.RawMessage, error) {
	return abischema.Generate(a, abischema.MethodType, abischema.Options{
		FlavourName:   flavourName,
		SchemaVersion: 1,
	})
}

// GenerateErrorSchema builds the decoded-argument schemas for every custom
// error in a and returns them keyed by ABI error name.
func GenerateErrorSchema(a *abi.ABI) (map[string]json.RawMessage, error) {
	return abischema.Generate(a, abischema.ErrorType, abischema.Options{
		FlavourName:   flavourName,
		SchemaVersion: 1,
	})
}
