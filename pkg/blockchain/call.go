// SPDX-License-Identifier: MIT

package blockchain

import (
	"context"
	"fmt"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
)

// Call looks up the plugin for flavourKey, asks it to encode the call, then
// executes it through bind.BoundContract using the client owned by the
// registry. The raw eth_call output is returned.
func (r *Registry) Call(ctx context.Context, flavourKey, method string, params any) ([]byte, error) {
	p, err := r.Lookup(flavourKey)
	if err != nil {
		return nil, err
	}
	if r.client == nil {
		return nil, fmt.Errorf("%w: registry has no Ethereum client", ErrCallFailed)
	}

	address := p.Address()
	if address == (common.Address{}) {
		return nil, fmt.Errorf("%w: %s has no contract address", ErrInvalidCallArgs, flavourKey)
	}

	input, err := p.Call(method, params)
	if err != nil {
		return nil, err
	}

	contract := bind.NewBoundContract(address, p.ABI(), r.client, nil, nil)
	output, err := contract.CallRaw(&bind.CallOpts{Context: ctx}, input)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrCallFailed, method, err)
	}
	return output, nil
}
