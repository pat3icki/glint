// SPDX-License-Identifier: MIT

// Package glintdough implements the blockchain.Plugin for the GlintDough
// ERC-1155 collateral-backed gift card contract.
//
// It is the reference implementation of the plugin model. The application
// (server) constructs a plugin with New and registers it explicitly; importing
// this package has no side effects.
package glintdough

import (
	"encoding/json"
	"fmt"
)

// topic0Locked returns the lower-case 0x-prefixed keccak256 event signature.
// The caller must hold p.mu (for reading).
func (p *GlintDoughPlugin) topic0Locked(name string) string {
	event, ok := p.abi.Events[name]
	if !ok {
		panic(fmt.Sprintf("glintdough: ABI has no event %q", name))
	}
	return event.ID.Hex()
}

// abiFragmentLocked returns the single-event ABI fragment as JSON.
// The caller must hold p.mu (for reading).
func (p *GlintDoughPlugin) abiFragmentLocked(name string) json.RawMessage {
	event, ok := p.abi.Events[name]
	if !ok {
		return json.RawMessage("{}")
	}
	data, err := json.Marshal(event)
	if err != nil {
		return json.RawMessage("{}")
	}
	return data
}
