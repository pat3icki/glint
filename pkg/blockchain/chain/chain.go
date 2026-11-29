// SPDX-License-Identifier: MIT

// Package chain wraps go-ethereum's ethclient to provide the single authorised
// path to EVM node access for the blockchain framework.
//
// No other package in this module may import ethclient directly.
package chain

import (
	"context"
	"fmt"
	"math/big"

	ethereum "github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
)

// Client wraps an ethclient.Client, exposing only the operations the
// framework needs.
type Client struct {
	inner *ethclient.Client
}

var (
	_ bind.ContractCaller          = (*Client)(nil)
	_ bind.PendingContractCaller   = (*Client)(nil)
	_ bind.BlockHashContractCaller = (*Client)(nil)
)

// Dial connects to the Ethereum node at rpcURL and returns a Client.
func Dial(ctx context.Context, rpcURL string) (*Client, error) {
	c, err := ethclient.DialContext(ctx, rpcURL)
	if err != nil {
		return nil, fmt.Errorf("chain: dial %s: %w", rpcURL, err)
	}
	return &Client{inner: c}, nil
}

// Close closes the underlying connection.
func (c *Client) Close() { c.inner.Close() }

// ChainID returns the chain ID of the connected network.
func (c *Client) ChainID(ctx context.Context) (*big.Int, error) {
	id, err := c.inner.ChainID(ctx)
	if err != nil {
		return nil, fmt.Errorf("chain: ChainID: %w", err)
	}
	return id, nil
}

// HeaderByNumber returns the block header for number n.
// Pass nil to get the latest header.
func (c *Client) HeaderByNumber(ctx context.Context, n *big.Int) (*types.Header, error) {
	h, err := c.inner.HeaderByNumber(ctx, n)
	if err != nil {
		return nil, fmt.Errorf("chain: HeaderByNumber(%v): %w", n, err)
	}
	return h, nil
}

// FilterLogs returns all logs matching q.
func (c *Client) FilterLogs(ctx context.Context, q ethereum.FilterQuery) ([]types.Log, error) {
	logs, err := c.inner.FilterLogs(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("chain: FilterLogs: %w", err)
	}
	return logs, nil
}

// CodeAt returns the bytecode deployed at contract. It satisfies the
// bind.ContractCaller requirement used by bind.BoundContract.
func (c *Client) CodeAt(ctx context.Context, contract common.Address, blockNumber *big.Int) ([]byte, error) {
	code, err := c.inner.CodeAt(ctx, contract, blockNumber)
	if err != nil {
		return nil, fmt.Errorf("chain: CodeAt(%s): %w", contract.Hex(), err)
	}
	return code, nil
}

// CallContract executes an eth_call described by call. Pass nil for
// blockNumber to call against the latest block. It satisfies
// bind.ContractCaller, the RPC capability used by Plugin.Call.
func (c *Client) CallContract(ctx context.Context, call ethereum.CallMsg, blockNumber *big.Int) ([]byte, error) {
	out, err := c.inner.CallContract(ctx, call, blockNumber)
	if err != nil {
		return nil, fmt.Errorf("chain: CallContract(%v): %w", call.To, err)
	}
	return out, nil
}

// PendingCodeAt returns the bytecode deployed at contract in the pending
// state. It supports bind.CallOpts.Pending.
func (c *Client) PendingCodeAt(ctx context.Context, contract common.Address) ([]byte, error) {
	code, err := c.inner.PendingCodeAt(ctx, contract)
	if err != nil {
		return nil, fmt.Errorf("chain: PendingCodeAt(%s): %w", contract.Hex(), err)
	}
	return code, nil
}

// PendingCallContract executes an eth_call against the pending state. It
// supports bind.CallOpts.Pending.
func (c *Client) PendingCallContract(ctx context.Context, call ethereum.CallMsg) ([]byte, error) {
	out, err := c.inner.PendingCallContract(ctx, call)
	if err != nil {
		return nil, fmt.Errorf("chain: PendingCallContract(%v): %w", call.To, err)
	}
	return out, nil
}

// CodeAtHash returns the bytecode deployed at contract in the state at
// blockHash. It supports bind.CallOpts.BlockHash.
func (c *Client) CodeAtHash(ctx context.Context, contract common.Address, blockHash common.Hash) ([]byte, error) {
	code, err := c.inner.CodeAtHash(ctx, contract, blockHash)
	if err != nil {
		return nil, fmt.Errorf("chain: CodeAtHash(%s, %s): %w", contract.Hex(), blockHash.Hex(), err)
	}
	return code, nil
}

// CallContractAtHash executes an eth_call against the state at blockHash. It
// supports bind.CallOpts.BlockHash.
func (c *Client) CallContractAtHash(ctx context.Context, call ethereum.CallMsg, blockHash common.Hash) ([]byte, error) {
	out, err := c.inner.CallContractAtHash(ctx, call, blockHash)
	if err != nil {
		return nil, fmt.Errorf("chain: CallContractAtHash(%v, %s): %w", call.To, blockHash.Hex(), err)
	}
	return out, nil
}

// LatestBlockNumber returns the number of the most recently finalised block.
func (c *Client) LatestBlockNumber(ctx context.Context) (int64, error) {
	h, err := c.HeaderByNumber(ctx, nil)
	if err != nil {
		return 0, err
	}
	return h.Number.Int64(), nil
}
