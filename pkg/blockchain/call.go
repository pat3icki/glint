// SPDX-License-Identifier: MIT

package blockchain

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"

	"github.com/pat3icki/glint/pkg/blockchain/schema"
)

// Call looks up the plugin for flavourName, validates params against the
// plugin's JSON Schema for method, asks it to encode the call, then executes
// it through bind.BoundContract using the client owned by the registry. The
// raw eth_call output is returned.
func (r *Registry) Call(ctx context.Context, flavourName, method string, params any) (out *Output, err error) {
	p, err := r.Lookup(flavourName)
	if err != nil {
		return nil, err
	}
	if r.client == nil {
		return nil, fmt.Errorf("%w: registry has no Ethereum client", ErrCallFailed)
	}

	address := p.Address()
	if address == (common.Address{}) {
		return nil, fmt.Errorf("%w: %s has no contract address", ErrInvalidCallArgs, flavourName)
	}

	params, err = normalizeParams(params)
	if err != nil {
		return nil, err
	}

	if err := r.validateCallParams(flavourName, method, p, params); err != nil {
		return nil, err
	}

	input, err := p.EncodeCaller(method, params)
	if err != nil {
		return nil, err
	}

	contract := bind.NewBoundContract(address, p.ABI(), r.client, nil, nil)
	outbytes, err := contract.CallRaw(&bind.CallOpts{Context: ctx}, input)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrCallFailed, method, err)
	}
	out = &Output{
		Data: outbytes,
		Aug:  p.ABI().Methods[method].Outputs,
	}
	out.DetectType()

	return out, nil
}

// validateCallParams checks params against the plugin's generated schema for
// method. Plugins without a schema for that method are left to their own Call
// validation. Compiled schemas are cached per registry because plugin ABIs and
// their generated schemas are immutable after construction.
func (r *Registry) validateCallParams(flavourName, method string, p Plugin, params any) error {
	raw := p.FunctionSchema(method)
	if len(raw) == 0 {
		return nil
	}

	cacheKey := flavourName + "\x00" + method
	r.mu.RLock()
	compiled := r.schemaCache[cacheKey]
	r.mu.RUnlock()
	if compiled == nil {
		var err error
		compiled, err = schema.Compile(raw)
		if err != nil {
			return fmt.Errorf("%w: %s %s: invalid function schema: %w", ErrInvalidCallArgs, flavourName, method, err)
		}
		r.mu.Lock()
		if existing := r.schemaCache[cacheKey]; existing != nil {
			compiled = existing
		} else {
			if r.schemaCache == nil {
				r.schemaCache = make(map[string]*schema.Schema)
			}
			r.schemaCache[cacheKey] = compiled
		}
		r.mu.Unlock()
	}

	data := params
	switch v := params.(type) {
	case nil:
		data = json.RawMessage("[]") // matches a zero-argument call
	case json.RawMessage:
		if len(v) == 0 {
			data = json.RawMessage("[]")
		}
	case []byte:
		if len(v) == 0 {
			data = json.RawMessage("[]")
		}
	}
	if err := compiled.Validate(data); err != nil {
		return fmt.Errorf("%w: %s %s: %w", ErrInvalidCallArgs, flavourName, method, err)
	}
	return nil
}
