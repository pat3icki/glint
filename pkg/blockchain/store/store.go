// SPDX-License-Identifier: MIT

// Package store wraps database/sql with the SQLite driver and exposes the
// only authorised path for reading and writing the blockchain tables.
//
// All SQL lives in github.com/pat3icki/glint/internal/db/queries; no other
// package constructs or executes SQL.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite" // registers the "sqlite" database/sql driver

	"github.com/pat3icki/glint/internal/db/queries"
	dbschema "github.com/pat3icki/glint/internal/db/schema"
	"github.com/pat3icki/glint/pkg/blockchain"
)

// Store wraps a SQLite connection and exposes typed methods for the
// blockchain schema. A Store obtained via WithTx wraps a single transaction.
type Store struct {
	db *sql.DB // nil when running inside a transaction
	tx *sql.Tx // non-nil when running inside a transaction
}

func (s *Store) q() *queries.Queries {
	var dbtx queries.DBTX = s.db
	if s.tx != nil {
		dbtx = s.tx
	}
	return queries.New(dbtx)
}

// New opens (or creates) the SQLite database at dsn and applies the
// idempotent schema. Any SQLite filename or URI accepted by modernc.org/sqlite
// works, for example "glint.db", "file:glint.db" or "file:glint.db?mode=memory".
//
// A single connection is used deliberately: SQLite serialises writers, keeping
// one connection also makes PRAGMA settings and transaction state predictable.
func New(ctx context.Context, dsn string) (*Store, error) {
	if dsn == "" {
		dsn = "file:glint.db"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	if _, err = db.ExecContext(ctx, dbschema.SQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: apply schema: %w", err)
	}
	if err = db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	return &Store{db: db}, nil
}

// Close releases the database connection.
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

// SetActor sets the actor recorded by the audit triggers. Call it inside a
// WithTx callback so that the change is rolled back with the transaction.
func (s *Store) SetActor(ctx context.Context, actor string) error {
	if err := s.q().SetActor(ctx, actor); err != nil {
		return fmt.Errorf("store: SetActor: %w", err)
	}
	return nil
}

// WithTx runs fn inside a transaction. If fn returns an error the transaction
// is rolled back; otherwise it is committed. Calls made while already inside
// a transaction simply reuse it (SQLite has no real nested transactions).
func (s *Store) WithTx(ctx context.Context, fn func(tx *Store) error) error {
	if s.tx != nil {
		return fn(s)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin tx: %w", err)
	}
	txStore := &Store{tx: tx}
	if err = fn(txStore); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	return nil
}

// SeedFlavour idempotently upserts all metadata for a plugin into the database.
// Safe to call at every startup; ON CONFLICT DO UPDATE lets schema changes propagate.
func (s *Store) SeedFlavour(ctx context.Context, p blockchain.Plugin) error {
	return s.WithTx(ctx, func(tx *Store) error {
		q := tx.q()
		flavourID := uuid.NewString()

		abiJSON, err := json.Marshal(p.ABI())
		if err != nil {
			return fmt.Errorf("store: SeedFlavour marshal abi: %w", err)
		}
		cfgJSON, err := json.Marshal(p.ConfigSchema())
		if err != nil {
			return fmt.Errorf("store: SeedFlavour marshal config schema: %w", err)
		}

		flavourID, err = q.UpsertFlavour(ctx, queries.UpsertFlavourParams{
			ID:            flavourID,
			FlavourKey:    p.FlavourKey(),
			DisplayName:   p.DisplayName(),
			Description:   nullString(p.Description()),
			Abi:           string(abiJSON),
			ConfigSchema:  string(cfgJSON),
			SchemaVersion: int64(p.SchemaVersion()),
		})
		if err != nil {
			return fmt.Errorf("store: SeedFlavour upsert flavour: %w", err)
		}

		for _, et := range p.EventTypes() {
			if err = q.UpsertEventType(ctx, queries.UpsertEventTypeParams{
				FlavourID:     flavourID,
				EventType:     et.Name,
				Category:      et.Category,
				Topic0:        nullString(et.Topic0),
				AbiFragment:   nullString(string(et.ABIFragment)),
				DataSchema:    string(et.DataSchema),
				SchemaVersion: int64(et.SchemaVersion),
			}); err != nil {
				return fmt.Errorf("store: SeedFlavour upsert event_type %s: %w", et.Name, err)
			}
		}

		for _, ent := range p.EntityTypes() {
			if err = q.UpsertEntityType(ctx, queries.UpsertEntityTypeParams{
				FlavourID:     flavourID,
				EntityType:    ent.Name,
				Description:   nullString(ent.Description),
				StateSchema:   string(ent.StateSchema),
				SchemaVersion: int64(ent.SchemaVersion),
			}); err != nil {
				return fmt.Errorf("store: SeedFlavour upsert entity_type %s: %w", ent.Name, err)
			}
		}

		slog.Info("store: seeded flavour", "flavour_key", p.FlavourKey(), "flavour_id", flavourID)
		return nil
	})
}

// InsertEvent inserts a decoded event row idempotently and returns its id.
// Returns ErrEventAlreadyIngested when the row already exists.
func (s *Store) InsertEvent(ctx context.Context, e *blockchain.DecodedEvent) (int64, error) {
	topics := e.Topics
	if topics == nil {
		topics = []string{}
	}
	topicsJSON, err := json.Marshal(topics)
	if err != nil {
		return 0, fmt.Errorf("store: marshal topics: %w", err)
	}
	data := e.Data
	if len(data) == 0 {
		data = json.RawMessage(`{}`)
	}
	blockTimestamp := ""
	if !e.BlockTimestamp.IsZero() {
		blockTimestamp = e.BlockTimestamp.UTC().Format(time.RFC3339Nano)
	}

	id, err := s.q().InsertEvent(ctx, queries.InsertEventParams{
		ContractID:     e.ContractID,
		FlavourID:      e.FlavourID,
		EventType:      e.EventType,
		SchemaVersion:  int64(e.SchemaVersion),
		TxHash:         e.TxHash,
		LogIndex:       int64(e.LogIndex),
		BlockNumber:    e.BlockNumber,
		BlockHash:      e.BlockHash,
		BlockTimestamp: blockTimestamp,
		Emitter:        e.Emitter,
		Topics:         string(topicsJSON),
		Data:           string(data),
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// ON CONFLICT DO NOTHING fired — already exists.
			return 0, blockchain.ErrEventAlreadyIngested
		}
		return 0, fmt.Errorf("store: InsertEvent: %w", err)
	}
	return id, nil
}

// UpsertEntity applies a single EntityMutation to blockchain_contract_entities.
func (s *Store) UpsertEntity(ctx context.Context, m *blockchain.EntityMutation) error {
	q := s.q()
	switch m.Op {
	case blockchain.OpUpsert:
		lastEventID := sql.NullInt64{}
		if m.LastEventID > 0 {
			lastEventID = sql.NullInt64{Int64: m.LastEventID, Valid: true}
		}
		if err := q.UpsertEntity(ctx, queries.UpsertEntityParams{
			ContractID:    m.ContractID,
			FlavourID:     m.FlavourID,
			EntityType:    m.EntityType,
			EntityKey:     m.EntityKey,
			State:         string(m.State),
			SchemaVersion: int64(m.SchemaVersion),
			LastEventID:   lastEventID,
			LastBlock:     sql.NullInt64{Int64: m.LastBlock, Valid: true},
		}); err != nil {
			return fmt.Errorf("store: UpsertEntity %s/%s: %w", m.EntityType, m.EntityKey, err)
		}
	case blockchain.OpDelete:
		if err := q.DeleteEntity(ctx, queries.DeleteEntityParams{
			ContractID: m.ContractID,
			EntityType: m.EntityType,
			EntityKey:  m.EntityKey,
		}); err != nil {
			return fmt.Errorf("store: DeleteEntity %s/%s: %w", m.EntityType, m.EntityKey, err)
		}
	default:
		return fmt.Errorf("store: unknown Op %d", m.Op)
	}
	return nil
}

// GetEntity fetches a single entity snapshot.
func (s *Store) GetEntity(ctx context.Context, ref blockchain.EntityRef) (*blockchain.EntitySnapshot, error) {
	row, err := s.q().GetEntity(ctx, queries.GetEntityParams{
		ContractID: ref.ContractID,
		EntityType: ref.EntityType,
		EntityKey:  ref.EntityKey,
	})
	if err != nil {
		return nil, fmt.Errorf("store: GetEntity: %w", err)
	}
	return &blockchain.EntitySnapshot{
		ContractID:    row.ContractID,
		FlavourID:     row.FlavourID,
		EntityType:    row.EntityType,
		EntityKey:     row.EntityKey,
		State:         []byte(row.State),
		SchemaVersion: int(row.SchemaVersion),
		LastEventID:   row.LastEventID,
		LastBlock:     row.LastBlock,
	}, nil
}

// AdvanceCursor upserts the ingestion cursor for a contract+indexer pair.
func (s *Store) AdvanceCursor(ctx context.Context, contractID, indexerName string, blockNumber int64, blockHash string) error {
	if err := s.q().AdvanceCursor(ctx, queries.AdvanceCursorParams{
		ContractID:      contractID,
		IndexerName:     indexerName,
		LastBlockNumber: blockNumber,
		LastBlockHash:   blockHash,
	}); err != nil {
		return fmt.Errorf("store: AdvanceCursor: %w", err)
	}
	return nil
}

// GetCursor returns the last ingested block number and hash for a contract+indexer.
// Returns ErrCursorNotFound when no cursor row exists yet.
func (s *Store) GetCursor(ctx context.Context, contractID, indexerName string) (int64, string, error) {
	row, err := s.q().GetCursor(ctx, queries.GetCursorParams{
		ContractID:  contractID,
		IndexerName: indexerName,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, "", blockchain.ErrCursorNotFound
		}
		return 0, "", fmt.Errorf("store: GetCursor: %w", err)
	}
	return row.LastBlockNumber, row.LastBlockHash, nil
}

// nullString maps an empty optional value to SQL NULL.
func nullString(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}
