// SPDX-License-Identifier: MIT

package tests

import (
	"context"
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum/ethclient"

	"github.com/pat3icki/glint/storage"
)

// Clients holds the two live-service clients used by integration tests.
type Clients struct {
	Eth   *ethclient.Client
	Store *storage.Store
}

// Close releases both clients. It is safe to call more than once.
func (c *Clients) Close() error {
	if c == nil {
		return nil
	}
	var errs []error
	if c.Eth != nil {
		c.Eth.Close()
		c.Eth = nil
	}
	if c.Store != nil {
		errs = append(errs, c.Store.Close())
		c.Store = nil
	}
	return errors.Join(errs...)
}

// GetEthClient connects to the local Anvil JSON-RPC server.
func GetEthClient(ctx context.Context) (*ethclient.Client, error) {
	client, err := ethclient.DialContext(ctx, rpcURL())
	if err != nil {
		return nil, fmt.Errorf("tests: dial eth client at %s: %w", rpcURL(), err)
	}
	if _, err := client.ChainID(ctx); err != nil {
		client.Close()
		return nil, fmt.Errorf("tests: check anvil chain id: %w", err)
	}
	return client, nil
}

// GetPostgresClient connects to the local PostgreSQL server and applies
// pending embedded migrations.
func GetPostgresClient(ctx context.Context) (*storage.Store, error) {
	store, err := storage.New(ctx, storage.Config{
		DSN:   postgresDSN(),
		Cache: storage.NewMemoryStore(),
	})
	if err != nil {
		return nil, fmt.Errorf("tests: connect postgres: %w", err)
	}
	if err := store.Migrate(ctx, true); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("tests: migrate postgres: %w", err)
	}
	if err := store.Ping(ctx); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("tests: ping postgres: %w", err)
	}
	return store, nil
}

// GetClients initializes both the Ethereum and PostgreSQL clients.
// Callers should call Close when finished.
func GetClients(ctx context.Context) (*Clients, error) {
	eth, err := GetEthClient(ctx)
	if err != nil {
		return nil, err
	}
	store, err := GetPostgresClient(ctx)
	if err != nil {
		eth.Close()
		return nil, err
	}
	return &Clients{Eth: eth, Store: store}, nil
}
