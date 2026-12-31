// SPDX-License-Identifier: MIT

// Package storage is the public persistence API for Glint. It owns PostgreSQL
// access through sqlc-generated queries and an optional go-memdb-backed cache.
package storage

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/storage/internal/queries"
)

// Store is the public storage client. It exposes grouped service interfaces,
// mirroring a godo-style API: Store.Flavour, Store.Ingest, Store.Event and
// Store.Entity. Store.Queries exposes the low-level sqlc-generated Querier.
//
// Service fields and Queries are bound snapshots for this client/transaction.
// They are initialized by New/WithTx and must not be reassigned by callers.
type Store struct {
	// Services used for communicating with the storage layer.
	Flavour FlavourService
	Ingest  IngestService
	Event   EventService
	Entity  EntityService

	// Queries is the low-level sqlc-generated Querier bound to this store/tx.
	// Prefer the typed services for cache-coordinated or domain operations.
	// Direct Queries calls bypass the Store lifecycle guard (Close may run
	// concurrently), so callers must not use them across Store.Close.
	Queries queries.Querier

	shared *sharedStore
	q      queries.Querier // sqlc interface, tx-bound inside WithTx

	// tx is non-nil only on a transaction-scoped copy created by WithTx.
	tx pgx.Tx

	// pending holds cache invalidations queued inside a transaction. They run
	// only after the outer transaction commits.
	pendingMu sync.Mutex
	pending   []func(*MemoryStore)
}

// FlavourDetails is the stored metadata for a registered flavour.
type FlavourDetails = blockchain.FlavourDetails

// FlavourService manages flavour registration and its ABI schemas.
type FlavourService interface {
	Register(ctx context.Context, p blockchain.Plugin) error
	Get(ctx context.Context, flavourName string) (*FlavourDetails, error)
	GetByContractAddress(ctx context.Context, network, contractAddress string) (*FlavourDetails, error)
	List(ctx context.Context) ([]FlavourDetails, error)
	// ABI schema methods are keyed by flavour name (Plugin.FlavourName()).
	UpdateABISchemas(ctx context.Context, schemas []ABISchema) error
	GetABISchema(ctx context.Context, key ABISchemaKey) (json.RawMessage, error)
	ListABISchemas(ctx context.Context, flavour, typ string) ([]ABISchema, error)
	ListABISchemasByFlavour(ctx context.Context, flavour string) ([]ABISchema, error)
}

// IngestService is the persistence boundary consumed by the ingest pipeline.
type IngestService interface {
	// GetFlavour returns the flavour of the contract, or ErrFlavourNotFound.
	GetFlavour(ctx context.Context, contractID uuid.UUID) (*FlavourDetails, error)
	// GetLatestBlock returns the last block already covered for the contract,
	// or blockchain.ErrBlockNotFound.
	GetLatestBlock(ctx context.Context, contractID uuid.UUID) (int64, error)
	SaveEvent(ctx context.Context, e *blockchain.DecodedEvent, mutations []blockchain.EntityMutation) (int64, error)
	GetCursor(ctx context.Context, contractID uuid.UUID, indexerName string) (int64, string, error)
	AdvanceCursor(ctx context.Context, contractID uuid.UUID, indexerName string, blockNumber int64, blockHash string) error
}

// EventService exposes direct event operations outside the ingest pipeline.
type EventService interface {
	InsertEvent(ctx context.Context, e *blockchain.DecodedEvent) (int64, error)
}

// EntityService exposes direct entity operations outside the ingest pipeline.
type EntityService interface {
	UpsertEntity(ctx context.Context, m *blockchain.EntityMutation) error
	GetEntity(ctx context.Context, ref blockchain.EntityRef) (*blockchain.EntitySnapshot, error)
}

// Config controls Store construction.
type Config struct {
	DSN      string       // PostgreSQL connection string; required
	MaxConns int32        // optional, zero keeps pgxpool default
	MinConns int32        // optional, zero keeps pgxpool default
	Cache    *MemoryStore // optional; nil disables caching
	Logger   *slog.Logger // optional; defaults to slog.Default()
}
