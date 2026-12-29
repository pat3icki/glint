// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/storage/internal/queries"
)

// sharedStore holds state shared by the root store and transaction-scoped copies.
// Keeping the mutex here avoids copying a sync.RWMutex in a shallow struct copy.
type sharedStore struct {
	pool  *pgxpool.Pool
	cache *MemoryStore
	log   *slog.Logger
	dsn   string

	// mu guards lifecycle state (closed), cache invalidations and cache
	// generations. It is never held across SQL calls or transaction callbacks.
	mu       sync.RWMutex
	closed   bool
	cacheGen uint64
}

type flavourService struct{ client *Store }

func (s *flavourService) Register(ctx context.Context, p blockchain.Plugin) error {
	return s.client.registerFlavour(ctx, p)
}

func (s *flavourService) Get(ctx context.Context, flavourKey string) (*FlavourDetails, error) {
	return s.client.getFlavour(ctx, flavourKey)
}

func (s *flavourService) GetByContractAddress(ctx context.Context, network, contractAddress string) (*FlavourDetails, error) {
	return s.client.getFlavourByContractAddress(ctx, network, contractAddress)
}

func (s *flavourService) List(ctx context.Context) ([]FlavourDetails, error) {
	return s.client.listFlavours(ctx)
}

func (s *flavourService) UpdateABISchemas(ctx context.Context, schemas []ABISchema) error {
	return s.client.updateABISchemas(ctx, schemas)
}

func (s *flavourService) GetABISchema(ctx context.Context, key ABISchemaKey) (json.RawMessage, error) {
	return s.client.getABISchema(ctx, key)
}

func (s *flavourService) ListABISchemas(ctx context.Context, flavour, typ string) ([]ABISchema, error) {
	return s.client.listABISchemas(ctx, flavour, typ)
}

func (s *flavourService) ListABISchemasByFlavour(ctx context.Context, flavour string) ([]ABISchema, error) {
	return s.client.listABISchemasByFlavour(ctx, flavour)
}

type ingestService struct{ client *Store }

func (s *ingestService) SaveEvent(ctx context.Context, e *blockchain.DecodedEvent, mutations []blockchain.EntityMutation) (int64, error) {
	return s.client.saveEvent(ctx, e, mutations)
}

func (s *ingestService) GetCursor(ctx context.Context, contractID uuid.UUID, indexerName string) (int64, string, error) {
	return s.client.getCursor(ctx, contractID, indexerName)
}

func (s *ingestService) AdvanceCursor(ctx context.Context, contractID uuid.UUID, indexerName string, blockNumber int64, blockHash string) error {
	return s.client.advanceCursor(ctx, contractID, indexerName, blockNumber, blockHash)
}

func (s *ingestService) GetFlavour(ctx context.Context, contractID uuid.UUID) (*FlavourDetails, error) {
	return s.client.getFlavourByContractID(ctx, contractID)
}

func (s *ingestService) GetLatestBlock(ctx context.Context, contractID uuid.UUID) (int64, error) {
	return s.client.getLatestBlock(ctx, contractID)
}

type eventService struct{ client *Store }

func (s *eventService) InsertEvent(ctx context.Context, e *blockchain.DecodedEvent) (int64, error) {
	return s.client.insertEvent(ctx, e)
}

type entityService struct{ client *Store }

func (s *entityService) UpsertEntity(ctx context.Context, m *blockchain.EntityMutation) error {
	return s.client.upsertEntity(ctx, m)
}

func (s *entityService) GetEntity(ctx context.Context, ref blockchain.EntityRef) (*blockchain.EntitySnapshot, error) {
	return s.client.getEntity(ctx, ref)
}

func (s *Store) initServices() {
	s.Flavour = &flavourService{client: s}
	s.Ingest = &ingestService{client: s}
	s.Event = &eventService{client: s}
	s.Entity = &entityService{client: s}
	s.Queries = s.q
}

// New opens a PostgreSQL pool, verifies connectivity, and returns the storage
// client. It does not apply migrations; call Migrate after New when the process
// owns schema management.
func New(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.DSN == "" {
		return nil, errors.New("storage: DSN is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	poolCfg, err := pgxpool.ParseConfig(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("storage: parse dsn: %w", err)
	}
	if cfg.MaxConns > 0 {
		poolCfg.MaxConns = cfg.MaxConns
	}
	if cfg.MinConns > 0 {
		poolCfg.MinConns = cfg.MinConns
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("storage: open postgres: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("storage: ping: %w", err)
	}

	s := &Store{
		shared: &sharedStore{
			pool:  pool,
			cache: cfg.Cache,
			log:   cfg.Logger,
			dsn:   cfg.DSN,
		},
		q: queries.New(pool),
	}
	s.initServices()
	return s, nil
}

// Migrate applies pending embedded PostgreSQL migrations using golang-migrate.
// When ignoreCurrent is true, an already-current database is not treated as an error.
func (s *Store) Migrate(ctx context.Context, ignoreCurrent bool) error {
	if err := s.checkOpen(); err != nil {
		return err
	}
	if s.tx != nil {
		return errors.New("storage: cannot migrate from a transaction-scoped store")
	}
	if err := applyMigrations(ctx, s.shared.dsn, ignoreCurrent); err != nil {
		if !ignoreCurrent && errors.Is(err, migrate.ErrNoChange) {
			return err
		}
		return fmt.Errorf("storage: apply migrations: %w", err)
	}
	return nil
}

// Ping verifies the database connection is still alive.
func (s *Store) Ping(ctx context.Context) error {
	if err := s.checkOpen(); err != nil {
		return err
	}
	if err := s.shared.pool.Ping(ctx); err != nil {
		return fmt.Errorf("storage: ping: %w", err)
	}
	return nil
}

// Close is idempotent and safe for concurrent callers.
func (s *Store) Close() error {
	sh := s.shared
	sh.mu.Lock()
	if sh.closed {
		sh.mu.Unlock()
		return nil
	}
	sh.closed = true
	sh.mu.Unlock()
	sh.pool.Close()
	return nil
}

func (s *Store) checkOpen() error {
	s.shared.mu.RLock()
	closed := s.shared.closed
	s.shared.mu.RUnlock()
	if closed {
		return errors.New("storage: store is closed")
	}
	return nil
}

// WithTx runs fn inside a transaction. Nested calls reuse the active
// transaction. Cache invalidations queued by fn run only after commit.
func (s *Store) WithTx(ctx context.Context, fn func(tx *Store) error) error {
	if fn == nil {
		return errors.New("storage: WithTx callback is nil")
	}
	if s.tx != nil {
		return fn(s)
	}
	if err := s.checkOpen(); err != nil {
		return err
	}

	tx, err := s.shared.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("storage: begin tx: %w", err)
	}
	txStore := &Store{
		shared: s.shared,
		q:      queries.New(tx),
		tx:     tx,
	}
	txStore.initServices()
	if err := fn(txStore); err != nil {
		_ = tx.Rollback(ctx)
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		_ = tx.Rollback(ctx)
		return fmt.Errorf("storage: commit: %w", err)
	}
	txStore.runPendingCacheOps()
	return nil
}

func (s *Store) runPendingCacheOps() {
	if s.shared.cache == nil {
		return
	}
	s.pendingMu.Lock()
	ops := s.pending
	s.pending = nil
	s.pendingMu.Unlock()
	if len(ops) == 0 {
		return
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	if s.shared.closed {
		return
	}
	s.shared.cacheGen++
	for _, op := range ops {
		op(s.shared.cache)
	}
}

func (s *Store) queueInvalidateABISchemas(flavour, typ string) {
	if s.shared.cache == nil {
		return
	}
	op := func(cache *MemoryStore) {
		cache.InvalidateABISchemas(flavour, typ)
	}
	if s.tx != nil {
		s.pendingMu.Lock()
		s.pending = append(s.pending, op)
		s.pendingMu.Unlock()
		return
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	if s.shared.closed {
		return
	}
	s.shared.cacheGen++
	op(s.shared.cache)
}

// cacheGeneration captures the current cache generation before a read-through
// query. A cache fill is only applied if the generation is unchanged, so a
// query racing with an invalidation cannot resurrect stale data.
func (s *Store) cacheGeneration() uint64 {
	s.shared.mu.RLock()
	defer s.shared.mu.RUnlock()
	return s.shared.cacheGen
}

func (s *Store) putCachedABISchemaIfCurrent(gen uint64, row ABISchema) {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	if s.shared.closed || s.shared.cache == nil || s.shared.cacheGen != gen {
		return
	}
	s.shared.cache.PutABISchemas([]ABISchema{row})
}

func (s *Store) replaceCachedABISchemasIfCurrent(gen uint64, flavour, typ string, rows []ABISchema) {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	if s.shared.closed || s.shared.cache == nil || s.shared.cacheGen != gen {
		return
	}
	s.shared.cache.ReplaceABISchemas(flavour, typ, rows)
}

// RegisterFlavour idempotently upserts a flavour and its event/entity type
// metadata. It is safe to call at every startup.

func (s *Store) getFlavour(ctx context.Context, flavourKey string) (*FlavourDetails, error) {
	if err := s.checkOpen(); err != nil {
		return nil, err
	}
	if flavourKey == "" {
		return nil, errors.New("storage: flavour key is required")
	}
	row, err := s.q.GetFlavourByKey(ctx, flavourKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("storage: flavour %q: %w", flavourKey, ErrFlavourNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("storage: get flavour %q: %w", flavourKey, err)
	}
	return flavourDetailsFromRow(row.ID, row.FlavourKey, row.DisplayName, row.Description, row.Abi, row.ConfigSchema, row.SchemaVersion, row.IsActive, row.Network, row.ChainID), nil
}

func (s *Store) getFlavourByContractAddress(ctx context.Context, network, contractAddress string) (*FlavourDetails, error) {
	if err := s.checkOpen(); err != nil {
		return nil, err
	}
	network = strings.TrimSpace(network)
	contractAddress = strings.ToLower(strings.TrimSpace(contractAddress))
	if network == "" {
		return nil, errors.New("storage: network is required")
	}
	if contractAddress == "" {
		return nil, errors.New("storage: contract address is required")
	}
	row, err := s.q.GetFlavourByContractAddress(ctx, queries.GetFlavourByContractAddressParams{
		EvmNetwork:         network,
		EvmContractAddress: contractAddress,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("storage: flavour for %s/%s: %w", network, contractAddress, ErrFlavourNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("storage: get flavour by contract %s/%s: %w", network, contractAddress, err)
	}
	return flavourDetailsFromRow(row.ID, row.FlavourKey, row.DisplayName, row.Description, row.Abi, row.ConfigSchema, row.SchemaVersion, row.IsActive, row.Network, row.ChainID), nil
}

func (s *Store) getFlavourByContractID(ctx context.Context, contractID uuid.UUID) (*FlavourDetails, error) {
	if err := s.checkOpen(); err != nil {
		return nil, err
	}
	if contractID == uuid.Nil {
		return nil, errors.New("storage: contract id is required")
	}
	row, err := s.q.GetFlavourByContractID(ctx, contractID.String())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("storage: flavour for contract %s: %w", contractID, ErrFlavourNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("storage: get flavour for contract %s: %w", contractID, err)
	}
	return flavourDetailsFromRow(row.ID, row.FlavourKey, row.DisplayName, row.Description, row.Abi, row.ConfigSchema, row.SchemaVersion, row.IsActive, row.Network, row.ChainID), nil
}

func (s *Store) getLatestBlock(ctx context.Context, contractID uuid.UUID) (int64, error) {
	if err := s.checkOpen(); err != nil {
		return 0, err
	}
	if contractID == uuid.Nil {
		return 0, errors.New("storage: contract id is required")
	}
	block, err := s.q.GetLatestBlock(ctx, contractID.String())
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("storage: contract %s: %w", contractID, blockchain.ErrBlockNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("storage: get latest block for contract %s: %w", contractID, err)
	}
	return block, nil
}

func (s *Store) listFlavours(ctx context.Context) ([]FlavourDetails, error) {
	if err := s.checkOpen(); err != nil {
		return nil, err
	}
	rows, err := s.q.ListFlavours(ctx)
	if err != nil {
		return nil, fmt.Errorf("storage: list flavours: %w", err)
	}
	out := make([]FlavourDetails, 0, len(rows))
	for _, row := range rows {
		out = append(out, *flavourDetailsFromRow(row.ID, row.FlavourKey, row.DisplayName, row.Description, row.Abi, row.ConfigSchema, row.SchemaVersion, row.IsActive, row.Network, row.ChainID))
	}
	return out, nil
}

func flavourDetailsFromRow(id, key, name, description string, abi, configSchema []byte, schemaVersion int32, isActive bool, network string, chainID int64) *FlavourDetails {
	return &FlavourDetails{
		ID:            id,
		FlavourKey:    key,
		DisplayName:   name,
		Description:   description,
		ABI:           json.RawMessage(cloneRaw(json.RawMessage(abi))),
		ConfigSchema:  json.RawMessage(cloneRaw(json.RawMessage(configSchema))),
		SchemaVersion: schemaVersion,
		IsActive:      isActive,
		Network:       network,
		ChainID:       uint64(chainID),
	}
}
func (s *Store) registerFlavour(ctx context.Context, p blockchain.Plugin) error {
	if p == nil {
		return errors.New("storage: nil plugin")
	}
	if p.FlavourName() == "" {
		return errors.New("storage: plugin FlavourName must not be empty")
	}
	if s.tx == nil {
		return s.WithTx(ctx, func(tx *Store) error {
			return tx.registerFlavour(ctx, p)
		})
	}

	flavourKey := p.FlavourName()
	flavourID := uuid.NewString()

	abiJSON, err := json.Marshal(p.ABI())
	if err != nil {
		return fmt.Errorf("storage: RegisterFlavour marshal abi: %w", err)
	}
	cfgRaw := p.ConfigSchema()
	if len(cfgRaw) == 0 {
		cfgRaw = json.RawMessage(`{}`)
	}
	cfgJSON, err := json.Marshal(cfgRaw)
	if err != nil {
		return fmt.Errorf("storage: RegisterFlavour marshal config schema: %w", err)
	}

	flavourID, err = s.q.UpsertFlavour(ctx, queries.UpsertFlavourParams{
		ID:            flavourID,
		FlavourKey:    flavourKey,
		DisplayName:   p.DisplayName(),
		Description:   pgtype.Text{String: p.Description(), Valid: p.Description() != ""},
		Abi:           json.RawMessage(abiJSON),
		ConfigSchema:  json.RawMessage(cfgJSON),
		SchemaVersion: int32(p.SchemaVersion()),
		Network:       p.Network(),
		ChainID:       int64(p.ChainID()),
	})
	if err != nil {
		return fmt.Errorf("storage: RegisterFlavour upsert flavour: %w", err)
	}

	for _, et := range p.EventTypes() {
		dataSchema := et.DataSchema
		if len(dataSchema) == 0 {
			dataSchema = json.RawMessage(`{}`)
		}
		if err := s.q.UpsertEventType(ctx, queries.UpsertEventTypeParams{
			FlavourID:     flavourID,
			EventType:     et.Name,
			Category:      et.Category,
			Topic0:        et.Topic0,
			AbiFragment:   string(et.ABIFragment),
			DataSchema:    json.RawMessage(dataSchema),
			SchemaVersion: int32(et.SchemaVersion),
		}); err != nil {
			return fmt.Errorf("storage: RegisterFlavour upsert event_type %s: %w", et.Name, err)
		}
	}

	for _, ent := range p.EntityTypes() {
		stateSchema := ent.StateSchema
		if len(stateSchema) == 0 {
			stateSchema = json.RawMessage(`{}`)
		}
		if err := s.q.UpsertEntityType(ctx, queries.UpsertEntityTypeParams{
			FlavourID:     flavourID,
			EntityType:    ent.Name,
			Description:   pgtype.Text{String: ent.Description, Valid: ent.Description != ""},
			StateSchema:   json.RawMessage(stateSchema),
			SchemaVersion: int32(ent.SchemaVersion),
		}); err != nil {
			return fmt.Errorf("storage: RegisterFlavour upsert entity_type %s: %w", ent.Name, err)
		}
	}

	s.queueInvalidateABISchemas(flavourKey, "")
	s.shared.log.Info("storage: registered flavour", "flavour_key", flavourKey, "flavour_id", flavourID)
	return nil
}

// InsertEvent inserts a decoded event row idempotently and returns its id.
// Returns blockchain.ErrEventAlreadyIngested when the row already exists.
func (s *Store) insertEvent(ctx context.Context, e *blockchain.DecodedEvent) (int64, error) {
	if e == nil {
		return 0, errors.New("storage: nil decoded event")
	}
	topics := e.Topics
	if topics == nil {
		topics = []string{}
	}
	topicsJSON, err := json.Marshal(topics)
	if err != nil {
		return 0, fmt.Errorf("storage: marshal topics: %w", err)
	}
	data := e.Data
	if len(data) == 0 {
		data = json.RawMessage(`{}`)
	}
	blockTimestamp := pgtype.Timestamptz{}
	if !e.BlockTimestamp.IsZero() {
		blockTimestamp = pgtype.Timestamptz{Time: e.BlockTimestamp.UTC(), Valid: true}
	}

	id, err := s.q.InsertEvent(ctx, queries.InsertEventParams{
		ContractID:     e.ContractID.String(),
		FlavourID:      e.FlavourID,
		EventType:      e.EventType,
		SchemaVersion:  int32(e.SchemaVersion),
		TxHash:         e.TxHash,
		LogIndex:       int32(e.LogIndex),
		BlockNumber:    e.BlockNumber,
		BlockHash:      e.BlockHash,
		BlockTimestamp: blockTimestamp,
		Emitter:        e.Emitter,
		Topics:         json.RawMessage(topicsJSON),
		Data:           json.RawMessage(data),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, blockchain.ErrEventAlreadyIngested
		}
		return 0, fmt.Errorf("storage: InsertEvent: %w", err)
	}
	return id, nil
}

// SaveEvent inserts an event and applies its entity mutations atomically.
func (s *Store) saveEvent(ctx context.Context, e *blockchain.DecodedEvent, mutations []blockchain.EntityMutation) (int64, error) {
	if e == nil {
		return 0, errors.New("storage: nil decoded event")
	}
	if s.tx == nil {
		var eventID int64
		err := s.WithTx(ctx, func(tx *Store) error {
			var err error
			eventID, err = tx.saveEvent(ctx, e, mutations)
			return err
		})
		if err != nil {
			return 0, err
		}
		return eventID, nil
	}

	eventID, err := s.insertEvent(ctx, e)
	if err != nil {
		return 0, err
	}
	applied := make([]blockchain.EntityMutation, len(mutations))
	copy(applied, mutations)
	for i := range applied {
		applied[i].LastEventID = eventID
		applied[i].LastBlock = e.BlockNumber
		if err := s.upsertEntity(ctx, &applied[i]); err != nil {
			return 0, fmt.Errorf("storage: SaveEvent upsert entity %s/%s: %w",
				applied[i].EntityType, applied[i].EntityKey, err)
		}
	}
	return eventID, nil
}

// UpsertEntity applies a single EntityMutation.
func (s *Store) upsertEntity(ctx context.Context, m *blockchain.EntityMutation) error {
	if m == nil {
		return errors.New("storage: nil entity mutation")
	}
	switch m.Op {
	case blockchain.OpUpsert:
		state := m.State
		if len(state) == 0 {
			state = json.RawMessage(`{}`)
		}
		lastEventID := pgtype.Int8{}
		if m.LastEventID > 0 {
			lastEventID = pgtype.Int8{Int64: m.LastEventID, Valid: true}
		}
		if err := s.q.UpsertEntity(ctx, queries.UpsertEntityParams{
			ContractID:    m.ContractID.String(),
			FlavourID:     m.FlavourID,
			EntityType:    m.EntityType,
			EntityKey:     m.EntityKey,
			State:         json.RawMessage(state),
			SchemaVersion: int32(m.SchemaVersion),
			LastEventID:   lastEventID,
			LastBlock:     pgtype.Int8{Int64: m.LastBlock, Valid: true},
		}); err != nil {
			return fmt.Errorf("storage: UpsertEntity %s/%s: %w", m.EntityType, m.EntityKey, err)
		}
	case blockchain.OpDelete:
		if err := s.q.DeleteEntity(ctx, queries.DeleteEntityParams{
			ContractID: m.ContractID.String(),
			EntityType: m.EntityType,
			EntityKey:  m.EntityKey,
		}); err != nil {
			return fmt.Errorf("storage: DeleteEntity %s/%s: %w", m.EntityType, m.EntityKey, err)
		}
	default:
		return fmt.Errorf("storage: unknown Op %d", m.Op)
	}
	return nil
}

// GetEntity fetches a single entity snapshot.
func (s *Store) getEntity(ctx context.Context, ref blockchain.EntityRef) (*blockchain.EntitySnapshot, error) {
	row, err := s.q.GetEntity(ctx, queries.GetEntityParams{
		ContractID: ref.ContractID.String(),
		EntityType: ref.EntityType,
		EntityKey:  ref.EntityKey,
	})
	if err != nil {
		return nil, fmt.Errorf("storage: GetEntity: %w", err)
	}
	contractID, err := uuid.Parse(row.ContractID)
	if err != nil {
		return nil, fmt.Errorf("storage: parse entity contract_id: %w", err)
	}
	return &blockchain.EntitySnapshot{
		ContractID:    contractID,
		FlavourID:     row.FlavourID,
		EntityType:    row.EntityType,
		EntityKey:     row.EntityKey,
		State:         cloneRaw(row.State),
		SchemaVersion: int(row.SchemaVersion),
		LastEventID:   row.LastEventID,
		LastBlock:     row.LastBlock,
	}, nil
}

// AdvanceCursor upserts the ingestion cursor for a contract+indexer pair.
func (s *Store) advanceCursor(ctx context.Context, contractID uuid.UUID, indexerName string, blockNumber int64, blockHash string) error {
	if err := s.q.AdvanceCursor(ctx, queries.AdvanceCursorParams{
		ContractID:      contractID.String(),
		IndexerName:     indexerName,
		LastBlockNumber: blockNumber,
		LastBlockHash:   blockHash,
	}); err != nil {
		return fmt.Errorf("storage: AdvanceCursor: %w", err)
	}
	return nil
}

// GetCursor returns the last ingested block number and hash for a contract+indexer.
// Returns blockchain.ErrCursorNotFound when no cursor row exists yet.
func (s *Store) getCursor(ctx context.Context, contractID uuid.UUID, indexerName string) (int64, string, error) {
	row, err := s.q.GetCursor(ctx, queries.GetCursorParams{
		ContractID:  contractID.String(),
		IndexerName: indexerName,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, "", blockchain.ErrCursorNotFound
		}
		return 0, "", fmt.Errorf("storage: GetCursor: %w", err)
	}
	return row.LastBlockNumber, row.LastBlockHash, nil
}

// UpdateABISchemas validates and upserts the supplied ABI schemas atomically.
func (s *Store) updateABISchemas(ctx context.Context, schemas []ABISchema) error {
	for i := range schemas {
		if err := validateABISchema(schemas[i]); err != nil {
			return fmt.Errorf("storage: UpdateABISchemas[%d]: %w", i, err)
		}
	}
	if len(schemas) == 0 {
		return nil
	}
	if s.tx == nil {
		return s.WithTx(ctx, func(tx *Store) error {
			return tx.updateABISchemas(ctx, schemas)
		})
	}

	affected := make(map[abiSchemaGroup]struct{})
	for _, schema := range schemas {
		if err := s.q.UpsertABISchema(ctx, queries.UpsertABISchemaParams{
			Flavour: schema.Flavour,
			Type:    schema.Type,
			Name:    schema.Name,
			Data:    cloneRaw(schema.Data),
		}); err != nil {
			return fmt.Errorf("storage: UpdateABISchemas %s/%s/%s: %w",
				schema.Flavour, schema.Type, schema.Name, err)
		}
		affected[abiSchemaGroup{flavour: schema.Flavour, typ: schema.Type}] = struct{}{}
	}
	for group := range affected {
		s.queueInvalidateABISchemas(group.flavour, group.typ)
	}
	return nil
}

// GetABISchema returns one ABI schema, using the cache as a read-through layer.
func (s *Store) getABISchema(ctx context.Context, key ABISchemaKey) (json.RawMessage, error) {
	useCache := s.shared.cache != nil && s.tx == nil
	if useCache {
		if data, ok := s.shared.cache.GetABISchema(key); ok {
			return data, nil
		}
	}
	var gen uint64
	if useCache {
		gen = s.cacheGeneration()
	}
	data, err := s.q.GetABISchema(ctx, queries.GetABISchemaParams{
		Flavour: key.Flavour,
		Type:    key.Type,
		Name:    key.Name,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrABISchemaNotFound
		}
		return nil, fmt.Errorf("storage: GetABISchema: %w", err)
	}
	out := cloneRaw(data)
	if useCache {
		s.putCachedABISchemaIfCurrent(gen, ABISchema{
			Flavour: key.Flavour,
			Type:    key.Type,
			Name:    key.Name,
			Data:    out,
		})
	}
	return out, nil
}

// ListABISchemas returns all schemas for a flavour/type group.
func (s *Store) listABISchemas(ctx context.Context, flavour, typ string) ([]ABISchema, error) {
	if flavour == "" {
		return nil, errors.New("storage: abi schema flavour is required")
	}
	if !validABISchemaType(typ) {
		return nil, fmt.Errorf("storage: invalid abi schema type %q (want event, function or error)", typ)
	}
	useCache := s.shared.cache != nil && s.tx == nil
	if useCache {
		if rows, ok := s.shared.cache.GetABISchemas(flavour, typ); ok {
			return rows, nil
		}
	}
	var gen uint64
	if useCache {
		gen = s.cacheGeneration()
	}
	rows, err := s.q.ListABISchemas(ctx, queries.ListABISchemasParams{
		Flavour: flavour,
		Type:    typ,
	})
	if err != nil {
		return nil, fmt.Errorf("storage: ListABISchemas: %w", err)
	}
	out := make([]ABISchema, 0, len(rows))
	for _, row := range rows {
		out = append(out, ABISchema{
			Flavour: row.Flavour,
			Type:    row.Type,
			Name:    row.Name,
			Data:    cloneRaw(row.Data),
		})
	}
	if useCache {
		s.replaceCachedABISchemasIfCurrent(gen, flavour, typ, out)
	}
	return out, nil
}

// ListABISchemasByFlavour returns all ABI schemas for a flavour across all types.
func (s *Store) listABISchemasByFlavour(ctx context.Context, flavour string) ([]ABISchema, error) {
	if flavour == "" {
		return nil, errors.New("storage: abi schema flavour is required")
	}
	rows, err := s.q.ListABISchemasByFlavour(ctx, flavour)
	if err != nil {
		return nil, fmt.Errorf("storage: ListABISchemasByFlavour: %w", err)
	}
	out := make([]ABISchema, 0, len(rows))
	for _, row := range rows {
		out = append(out, ABISchema{
			Flavour: row.Flavour,
			Type:    row.Type,
			Name:    row.Name,
			Data:    cloneRaw(row.Data),
		})
	}
	return out, nil
}
