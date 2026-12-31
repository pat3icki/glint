// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	gethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pat3icki/glint/pkg/blockchain"
)

const (
	testFlavourName = "test-flavour"
	testFlavourID  = "33333333-3333-4333-8333-333333333333"
	testIssuerID   = "11111111-1111-4111-8111-111111111111"
	testAddress    = "0x0000000000000000000000000000000000000001"
	testTxHash     = "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testBlockHash  = "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	testTopic0     = "0x1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"
)

var testContractID = uuid.MustParse("22222222-2222-4222-8222-222222222222")

type testPlugin struct {
	key          string
	displayName  string
	description  string
	version      int
	configSchema json.RawMessage
	events       []blockchain.EventType
	entities     []blockchain.EntityType
}

func newTestPlugin() testPlugin {
	return testPlugin{
		key:          testFlavourName,
		displayName:  "Test Flavour",
		description:  "a plugin used by storage tests",
		version:      1,
		configSchema: json.RawMessage(`{"type":"object"}`),
		events: []blockchain.EventType{{
			Name:          "TestEvent",
			Category:      "test",
			Topic0:        testTopic0,
			DataSchema:    json.RawMessage(`{"type":"object"}`),
			SchemaVersion: 1,
		}},
		entities: []blockchain.EntityType{{
			Name:          "thing",
			Description:   "a derived thing",
			StateSchema:   json.RawMessage(`{"type":"object"}`),
			SchemaVersion: 1,
		}},
	}
}

func (p testPlugin) FlavourName() string                { return p.key }
func (p testPlugin) Network() string                    { return "testnet" }
func (p testPlugin) ChainID() uint64                    { return 1 }
func (p testPlugin) DisplayName() string                { return p.displayName }
func (p testPlugin) Description() string                { return p.description }
func (p testPlugin) SchemaVersion() int                 { return p.version }
func (p testPlugin) ConfigSchema() json.RawMessage      { return p.configSchema }
func (p testPlugin) Address() common.Address            { return common.Address{} }
func (p testPlugin) ContractID() uuid.UUID              { return uuid.Nil }
func (p testPlugin) SetContractID(uuid.UUID)            {}
func (p testPlugin) ABI() abi.ABI                       { return abi.ABI{} }
func (p testPlugin) EventTypes() []blockchain.EventType { return p.events }
func (p testPlugin) EntityTypes() []blockchain.EntityType {
	return p.entities
}
func (p testPlugin) DecodeEvent(context.Context, gethtypes.Log) (*blockchain.DecodedEvent, error) {
	return nil, nil
}
func (p testPlugin) Project(context.Context, *blockchain.DecodedEvent) ([]blockchain.EntityMutation, error) {
	return nil, nil
}
func (p testPlugin) FunctionSchema(string) json.RawMessage      { return nil }
func (p testPlugin) ABISchemas() []blockchain.ABISchema         { return nil }
func (p testPlugin) EncodeCaller(string, any) ([]byte, error)   { return nil, nil }
func (p testPlugin) EncodeTransact(string, any) ([]byte, error) { return nil, nil }

func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("GLINT_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("GLINT_TEST_DATABASE_URL is not set; skipping PostgreSQL integration tests")
	}
	return dsn
}

func resetTestSchema(t *testing.T, dsn string) {
	t.Helper()
	ctx := context.Background()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse test dsn: %v", err)
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect test dsn: %v", err)
	}
	defer conn.Close(ctx)

	if _, err := conn.Exec(ctx, `DROP SCHEMA IF EXISTS blockchain CASCADE`); err != nil {
		t.Fatalf("drop blockchain schema: %v", err)
	}
	if _, err := conn.Exec(ctx, `DROP TABLE IF EXISTS public.issuers CASCADE`); err != nil {
		t.Fatalf("drop issuers table: %v", err)
	}
	if _, err := conn.Exec(ctx, `DROP TABLE IF EXISTS public.schema_migrations CASCADE`); err != nil {
		t.Fatalf("drop schema_migrations table: %v", err)
	}
}

func newTestStore(t *testing.T, opts ...func(*Config)) (*Store, context.Context) {
	t.Helper()
	dsn := testDSN(t)
	resetTestSchema(t, dsn)

	cfg := Config{DSN: dsn}
	for _, opt := range opts {
		opt(&cfg)
	}
	ctx := context.Background()
	s, err := New(ctx, cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Migrate(ctx, true); err != nil {
		_ = s.Close()
		t.Fatalf("Migrate: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, ctx
}

func withCache(cache *MemoryStore) func(*Config) {
	return func(cfg *Config) { cfg.Cache = cache }
}

func poolOf(t *testing.T, s *Store) *pgxpool.Pool {
	t.Helper()
	return s.shared.pool
}

func lookupFlavourID(t *testing.T, ctx context.Context, s *Store, key string) string {
	t.Helper()
	var id string
	if err := poolOf(t, s).QueryRow(ctx,
		`SELECT id::text FROM blockchain.glint_flavours WHERE flavour_name = $1`, key,
	).Scan(&id); err != nil {
		t.Fatalf("lookup flavour %q: %v", key, err)
	}
	return id
}

func seedContract(t *testing.T, ctx context.Context, s *Store, flavourID string) uuid.UUID {
	t.Helper()
	pool := poolOf(t, s)
	if _, err := pool.Exec(ctx,
		`INSERT INTO issuers (id, email, password_hash, organization_name)
		 VALUES ($1, $2, $3, $4)`,
		testIssuerID, "test@example.com", "hash", "Acme",
	); err != nil {
		t.Fatalf("seed issuer: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO blockchain.contracts
		     (id, issuer_id, flavour_id, name, evm_network, evm_contract_address)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		testContractID.String(), testIssuerID, flavourID, "test", "local", testAddress,
	); err != nil {
		t.Fatalf("seed contract: %v", err)
	}
	return testContractID
}

func testEvent(contractID uuid.UUID, flavourID string, logIndex int) *blockchain.DecodedEvent {
	return &blockchain.DecodedEvent{
		ContractID:     contractID,
		FlavourID:      flavourID,
		EventType:      "TestEvent",
		SchemaVersion:  1,
		TxHash:         testTxHash,
		LogIndex:       logIndex,
		BlockNumber:    42,
		BlockHash:      testBlockHash,
		BlockTimestamp: time.Unix(1700000000, 0).UTC(),
		Emitter:        testAddress,
		Topics:         []string{testTopic0},
		Data:           json.RawMessage(`{"value":1}`),
	}
}

func setupFlavourAndContract(t *testing.T, ctx context.Context, s *Store) (flavourID string, contractID uuid.UUID) {
	t.Helper()
	if err := s.Flavour.Register(ctx, newTestPlugin()); err != nil {
		t.Fatalf("RegisterFlavour: %v", err)
	}
	flavourID = lookupFlavourID(t, ctx, s, testFlavourName)
	contractID = seedContract(t, ctx, s, flavourID)
	return flavourID, contractID
}

func TestNewValidation(t *testing.T) {
	if _, err := New(context.Background(), Config{}); err == nil {
		t.Fatal("New with empty DSN succeeded, want error")
	}
}

func latestMigrationVersion() (int, error) {
	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return 0, err
	}
	var max int
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".up.sql") {
			continue
		}
		var v int
		if _, err := fmt.Sscanf(e.Name(), "%d_", &v); err != nil {
			return 0, fmt.Errorf("parse migration %q: %w", e.Name(), err)
		}
		if v > max {
			max = v
		}
	}
	return max, nil
}

func TestMigrateAppliesMigrationsIdempotently(t *testing.T) {
	s, ctx := newTestStore(t)
	s2, err := New(ctx, Config{DSN: testDSN(t)})
	if err != nil {
		t.Fatalf("second New on migrated database: %v", err)
	}
	defer func() { _ = s2.Close() }()
	if err := s2.Migrate(ctx, true); err != nil {
		t.Fatalf("second Migrate (ignoreCurrent=true): %v", err)
	}
	if err := s2.Migrate(ctx, false); err == nil {
		t.Fatal("second Migrate (ignoreCurrent=false) succeeded, want ErrNoChange")
	}

	var version int64
	var dirty bool
	if err := poolOf(t, s).QueryRow(ctx,
		`SELECT version, dirty FROM public.schema_migrations`,
	).Scan(&version, &dirty); err != nil {
		t.Fatalf("query schema_migrations: %v", err)
	}
	wantVersion, err := latestMigrationVersion()
	if err != nil {
		t.Fatalf("latestMigrationVersion: %v", err)
	}
	if version != int64(wantVersion) || dirty {
		t.Fatalf("schema_migrations = (version=%d, dirty=%v), want (%d, false)", version, dirty, wantVersion)
	}
	if err := s2.Flavour.Register(ctx, newTestPlugin()); err != nil {
		t.Fatalf("RegisterFlavour on second store: %v", err)
	}
}

func TestStoreLifecycle(t *testing.T) {
	s, ctx := newTestStore(t)
	flavourID, contractID := setupFlavourAndContract(t, ctx, s)

	event := testEvent(contractID, flavourID, 3)
	var eventID int64
	if err := s.WithTx(ctx, func(tx *Store) error {
		var err error
		eventID, err = tx.Event.InsertEvent(ctx, event)
		return err
	}); err != nil {
		t.Fatalf("InsertEvent: %v", err)
	}
	if eventID <= 0 {
		t.Fatalf("InsertEvent id = %d, want > 0", eventID)
	}

	if _, err := s.Event.InsertEvent(ctx, event); !errors.Is(err, blockchain.ErrEventAlreadyIngested) {
		t.Fatalf("duplicate InsertEvent error = %v, want ErrEventAlreadyIngested", err)
	}

	mutation := &blockchain.EntityMutation{
		Op:            blockchain.OpUpsert,
		ContractID:    contractID,
		FlavourID:     flavourID,
		EntityType:    "thing",
		EntityKey:     "key-1",
		State:         json.RawMessage(`{"n":1}`),
		SchemaVersion: 1,
		LastEventID:   eventID,
		LastBlock:     event.BlockNumber,
	}
	if err := s.Entity.UpsertEntity(ctx, mutation); err != nil {
		t.Fatalf("UpsertEntity: %v", err)
	}
	snap, err := s.Entity.GetEntity(ctx, blockchain.EntityRef{ContractID: contractID, EntityType: "thing", EntityKey: "key-1"})
	if err != nil {
		t.Fatalf("GetEntity: %v", err)
	}
	if string(snap.State) != `{"n": 1}` || snap.LastEventID != eventID || snap.LastBlock != 42 {
		t.Fatalf("GetEntity = %+v", snap)
	}

	mutation.Op = blockchain.OpDelete
	if err := s.Entity.UpsertEntity(ctx, mutation); err != nil {
		t.Fatalf("DeleteEntity: %v", err)
	}
	if _, err := s.Entity.GetEntity(ctx, blockchain.EntityRef{ContractID: contractID, EntityType: "thing", EntityKey: "key-1"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("GetEntity after delete error = %v, want pgx.ErrNoRows", err)
	}

	if _, _, err := s.Ingest.GetCursor(ctx, contractID, "main"); !errors.Is(err, blockchain.ErrCursorNotFound) {
		t.Fatalf("GetCursor (missing) error = %v, want ErrCursorNotFound", err)
	}
	if err := s.Ingest.AdvanceCursor(ctx, contractID, "main", 42, event.BlockHash); err != nil {
		t.Fatalf("AdvanceCursor: %v", err)
	}
	block, hash, err := s.Ingest.GetCursor(ctx, contractID, "main")
	if err != nil || block != 42 || hash != event.BlockHash {
		t.Fatalf("GetCursor = (%d, %q, %v)", block, hash, err)
	}
	if err := s.Ingest.AdvanceCursor(ctx, contractID, "main", 100, ""); err != nil {
		t.Fatalf("AdvanceCursor (update): %v", err)
	}
	block, hash, err = s.Ingest.GetCursor(ctx, contractID, "main")
	if err != nil || block != 100 || hash != "" {
		t.Fatalf("GetCursor after update = (%d, %q, %v)", block, hash, err)
	}
}

func TestSaveEventAtomic(t *testing.T) {
	t.Run("inserts event and mutations", func(t *testing.T) {
		s, ctx := newTestStore(t)
		flavourID, contractID := setupFlavourAndContract(t, ctx, s)
		event := testEvent(contractID, flavourID, 0)
		mutations := []blockchain.EntityMutation{{
			Op:            blockchain.OpUpsert,
			ContractID:    contractID,
			FlavourID:     flavourID,
			EntityType:    "thing",
			EntityKey:     "key-1",
			State:         json.RawMessage(`{"n":1}`),
			SchemaVersion: 1,
		}}

		eventID, err := s.Ingest.SaveEvent(ctx, event, mutations)
		if err != nil {
			t.Fatalf("SaveEvent: %v", err)
		}
		if eventID <= 0 {
			t.Fatalf("eventID = %d", eventID)
		}
		if mutations[0].LastEventID != 0 || mutations[0].LastBlock != 0 {
			t.Fatalf("SaveEvent mutated caller mutations: %+v", mutations[0])
		}
		snap, err := s.Entity.GetEntity(ctx, blockchain.EntityRef{ContractID: contractID, EntityType: "thing", EntityKey: "key-1"})
		if err != nil {
			t.Fatalf("GetEntity: %v", err)
		}
		if string(snap.State) != `{"n": 1}` || snap.LastEventID != eventID || snap.LastBlock != event.BlockNumber {
			t.Fatalf("GetEntity = %+v, eventID=%d", snap, eventID)
		}
	})

	t.Run("duplicate event skips mutations", func(t *testing.T) {
		s, ctx := newTestStore(t)
		flavourID, contractID := setupFlavourAndContract(t, ctx, s)
		event := testEvent(contractID, flavourID, 0)
		if _, err := s.Ingest.SaveEvent(ctx, event, nil); err != nil {
			t.Fatalf("first SaveEvent: %v", err)
		}
		duplicate := []blockchain.EntityMutation{{
			Op:            blockchain.OpUpsert,
			ContractID:    contractID,
			FlavourID:     flavourID,
			EntityType:    "thing",
			EntityKey:     "should-not-exist",
			State:         json.RawMessage(`{"n":1}`),
			SchemaVersion: 1,
		}}
		if _, err := s.Ingest.SaveEvent(ctx, event, duplicate); !errors.Is(err, blockchain.ErrEventAlreadyIngested) {
			t.Fatalf("duplicate SaveEvent error = %v, want ErrEventAlreadyIngested", err)
		}
		if _, err := s.Entity.GetEntity(ctx, blockchain.EntityRef{
			ContractID: contractID, EntityType: "thing", EntityKey: "should-not-exist",
		}); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("mutation from duplicate event was applied: err = %v", err)
		}
	})

	t.Run("mutation failure rolls back event", func(t *testing.T) {
		s, ctx := newTestStore(t)
		flavourID, contractID := setupFlavourAndContract(t, ctx, s)
		event := testEvent(contractID, flavourID, 7)
		mutations := []blockchain.EntityMutation{{
			Op:            blockchain.OpUpsert,
			ContractID:    contractID,
			FlavourID:     flavourID,
			EntityType:    "missing-entity-type",
			EntityKey:     "key-1",
			State:         json.RawMessage(`{"n":1}`),
			SchemaVersion: 1,
		}}
		if _, err := s.Ingest.SaveEvent(ctx, event, mutations); err == nil {
			t.Fatal("SaveEvent with invalid entity type succeeded")
		}
		if mutations[0].LastEventID != 0 || mutations[0].LastBlock != 0 {
			t.Fatalf("failed SaveEvent mutated caller mutations: %+v", mutations[0])
		}
		// The event insert must have rolled back, so inserting it again succeeds.
		if _, err := s.Event.InsertEvent(ctx, event); err != nil {
			t.Fatalf("event was not rolled back: retry InsertEvent: %v", err)
		}
	})
}

func TestRegisterFlavour(t *testing.T) {
	t.Run("persists flavour and child rows", func(t *testing.T) {
		s, ctx := newTestStore(t)
		p := newTestPlugin()
		if err := s.Flavour.Register(ctx, p); err != nil {
			t.Fatalf("RegisterFlavour: %v", err)
		}
		pool := poolOf(t, s)
		var (
			id, key, name, desc, abiText, cfgText, network string
			version                                        int32
			chainID                                        int64
		)
		if err := pool.QueryRow(ctx,
			`SELECT id::text, flavour_name, display_name, COALESCE(description, ''),
			        abi::text, config_schema::text, schema_version, network, chain_id
			 FROM blockchain.glint_flavours WHERE flavour_name = $1`, testFlavourName,
		).Scan(&id, &key, &name, &desc, &abiText, &cfgText, &version, &network, &chainID); err != nil {
			t.Fatalf("query flavour: %v", err)
		}
		if key != testFlavourName || name != p.displayName || desc != p.description || version != 1 {
			t.Fatalf("flavour row = id=%s key=%s name=%s desc=%s version=%d", id, key, name, desc, version)
		}
		if network != "testnet" || chainID != 1 {
			t.Fatalf("flavour network/chain = %s/%d, want testnet/1", network, chainID)
		}
		if !json.Valid([]byte(abiText)) || !json.Valid([]byte(cfgText)) {
			t.Fatalf("invalid JSON in flavour row: abi=%s cfg=%s", abiText, cfgText)
		}

		var eventCategory, topic0 string
		var dataSchema, abiFragment string
		if err := pool.QueryRow(ctx,
			`SELECT category, topic0::text, data_schema::text, COALESCE(abi_fragment::text, '')
			 FROM blockchain.flavour_event_types WHERE flavour_id = $1 AND event_type = 'TestEvent'`, id,
		).Scan(&eventCategory, &topic0, &dataSchema, &abiFragment); err != nil {
			t.Fatalf("query event type: %v", err)
		}
		if eventCategory != "test" || topic0 != testTopic0 || dataSchema == "" {
			t.Fatalf("event type row = category=%s topic0=%s schema=%s", eventCategory, topic0, dataSchema)
		}

		var entityDesc, stateSchema string
		if err := pool.QueryRow(ctx,
			`SELECT description, state_schema::text
			 FROM blockchain.flavour_entity_types WHERE flavour_id = $1 AND entity_type = 'thing'`, id,
		).Scan(&entityDesc, &stateSchema); err != nil {
			t.Fatalf("query entity type: %v", err)
		}
		if entityDesc != "a derived thing" || stateSchema == "" {
			t.Fatalf("entity type row = desc=%s schema=%s", entityDesc, stateSchema)
		}
	})

	t.Run("re-registration updates idempotently", func(t *testing.T) {
		s, ctx := newTestStore(t)
		p := newTestPlugin()
		if err := s.Flavour.Register(ctx, p); err != nil {
			t.Fatalf("first RegisterFlavour: %v", err)
		}
		id := lookupFlavourID(t, ctx, s, testFlavourName)

		p.displayName = "Renamed Flavour"
		p.description = "updated description"
		p.version = 2
		p.events[0].Category = "updated-category"
		p.events[0].DataSchema = json.RawMessage(`{"type":"object","properties":{"x":{"type":"string"}}}`)
		p.events[0].SchemaVersion = 2
		p.entities[0].Description = "updated thing"
		p.entities[0].StateSchema = json.RawMessage(`{"type":"object","required":["x"]}`)
		p.entities[0].SchemaVersion = 2
		if err := s.Flavour.Register(ctx, p); err != nil {
			t.Fatalf("second RegisterFlavour: %v", err)
		}
		if got := lookupFlavourID(t, ctx, s, testFlavourName); got != id {
			t.Fatalf("flavour id changed: %s -> %s", id, got)
		}

		var name, desc string
		var version int32
		if err := poolOf(t, s).QueryRow(ctx,
			`SELECT display_name, description, schema_version FROM blockchain.glint_flavours WHERE id = $1`, id,
		).Scan(&name, &desc, &version); err != nil {
			t.Fatalf("query flavour: %v", err)
		}
		if name != p.displayName || desc != p.description || version != 2 {
			t.Fatalf("flavour after update = %s / %s / %d", name, desc, version)
		}

		var eventCategory, entityDesc string
		var eventVersion, entityVersion int32
		if err := poolOf(t, s).QueryRow(ctx,
			`SELECT category, schema_version FROM blockchain.flavour_event_types
			 WHERE flavour_id = $1 AND event_type = 'TestEvent'`, id,
		).Scan(&eventCategory, &eventVersion); err != nil {
			t.Fatalf("query event type: %v", err)
		}
		if eventCategory != "updated-category" || eventVersion != 2 {
			t.Fatalf("event type = %s / %d", eventCategory, eventVersion)
		}
		if err := poolOf(t, s).QueryRow(ctx,
			`SELECT description, schema_version FROM blockchain.flavour_entity_types
			 WHERE flavour_id = $1 AND entity_type = 'thing'`, id,
		).Scan(&entityDesc, &entityVersion); err != nil {
			t.Fatalf("query entity type: %v", err)
		}
		if entityDesc != "updated thing" || entityVersion != 2 {
			t.Fatalf("entity type = %s / %d", entityDesc, entityVersion)
		}

		var eventCount, entityCount int
		_ = poolOf(t, s).QueryRow(ctx, `SELECT count(*) FROM blockchain.flavour_event_types WHERE flavour_id = $1`, id).Scan(&eventCount)
		_ = poolOf(t, s).QueryRow(ctx, `SELECT count(*) FROM blockchain.flavour_entity_types WHERE flavour_id = $1`, id).Scan(&entityCount)
		if eventCount != 1 || entityCount != 1 {
			t.Fatalf("child row counts = events %d, entities %d", eventCount, entityCount)
		}
	})

	t.Run("failure rolls back flavour and child rows", func(t *testing.T) {
		s, ctx := newTestStore(t)
		p := newTestPlugin()
		p.events[0].Topic0 = "not-a-hash"
		if err := s.Flavour.Register(ctx, p); err == nil {
			t.Fatal("RegisterFlavour with invalid topic0 succeeded")
		}
		var count int
		if err := poolOf(t, s).QueryRow(ctx, `SELECT count(*) FROM blockchain.glint_flavours`).Scan(&count); err != nil {
			t.Fatalf("count flavours: %v", err)
		}
		if count != 0 {
			t.Fatalf("flavours count = %d after rollback, want 0", count)
		}
		if err := poolOf(t, s).QueryRow(ctx, `SELECT count(*) FROM blockchain.flavour_event_types`).Scan(&count); err != nil {
			t.Fatalf("count event types: %v", err)
		}
		if count != 0 {
			t.Fatalf("event types count = %d after rollback, want 0", count)
		}
	})

	t.Run("invalidates ABI schema cache after commit", func(t *testing.T) {
		cache := NewMemoryStore()
		s, ctx := newTestStore(t, withCache(cache))
		p := newTestPlugin()
		if err := s.Flavour.Register(ctx, p); err != nil {
			t.Fatalf("RegisterFlavour: %v", err)
		}
		key := ABISchemaKey{FlavourName: testFlavourName, Type: "event", Name: "TestEvent"}
		if err := s.Flavour.UpdateABISchemas(ctx, []ABISchema{{
			FlavourName: testFlavourName, Type: "event", Name: "TestEvent",
			Data: json.RawMessage(`{"type":"object"}`),
		}}); err != nil {
			t.Fatalf("UpdateABISchemas: %v", err)
		}
		if _, err := s.Flavour.GetABISchema(ctx, key); err != nil {
			t.Fatalf("GetABISchema: %v", err)
		}
		if _, ok := cache.GetABISchema(key); !ok {
			t.Fatal("schema was not cached by read-through")
		}
		if err := s.Flavour.Register(ctx, p); err != nil {
			t.Fatalf("second RegisterFlavour: %v", err)
		}
		if _, ok := cache.GetABISchema(key); ok {
			t.Fatal("ABI schema cache was not invalidated by RegisterFlavour")
		}
	})
}

func TestABISchemasCRUD(t *testing.T) {
	cache := NewMemoryStore()
	s, ctx := newTestStore(t, withCache(cache))
	if err := s.Flavour.Register(ctx, newTestPlugin()); err != nil {
		t.Fatalf("RegisterFlavour: %v", err)
	}

	rows := []ABISchema{
		{FlavourName: testFlavourName, Type: "event", Name: "Zed", Data: json.RawMessage(`{"title":"zed"}`)},
		{FlavourName: testFlavourName, Type: "event", Name: "Alpha", Data: json.RawMessage(`{"title":"alpha"}`)},
		{FlavourName: testFlavourName, Type: "function", Name: "doThing", Data: json.RawMessage(`{"title":"doThing"}`), CallKind: "transact", StateMutability: "nonpayable"},
		{FlavourName: testFlavourName, Type: "error", Name: "BadThing", Data: json.RawMessage(`{"title":"BadThing"}`)},
	}
	if err := s.Flavour.UpdateABISchemas(ctx, rows); err != nil {
		t.Fatalf("UpdateABISchemas: %v", err)
	}

	got, err := s.Flavour.GetABISchema(ctx, ABISchemaKey{FlavourName: testFlavourName, Type: "event", Name: "Alpha"})
	if err != nil {
		t.Fatalf("GetABISchema: %v", err)
	}
	if string(got) != `{"title": "alpha"}` {
		t.Fatalf("GetABISchema data = %s", got)
	}

	events, err := s.Flavour.ListABISchemas(ctx, testFlavourName, "event")
	if err != nil {
		t.Fatalf("ListABISchemas: %v", err)
	}
	if len(events) != 2 || events[0].Name != "Alpha" || events[1].Name != "Zed" {
		t.Fatalf("ListABISchemas = %+v", events)
	}
	functions, err := s.Flavour.ListABISchemas(ctx, testFlavourName, "function")
	if err != nil {
		t.Fatalf("ListABISchemas function: %v", err)
	}
	if len(functions) != 1 || functions[0].Name != "doThing" ||
		functions[0].CallKind != "transact" || functions[0].StateMutability != "nonpayable" {
		t.Fatalf("ListABISchemas function = %+v", functions)
	}
	byFlavour, err := s.Flavour.ListABISchemasByFlavour(ctx, testFlavourName)
	if err != nil {
		t.Fatalf("ListABISchemasByFlavour: %v", err)
	}
	for _, row := range byFlavour {
		if row.Type != "function" {
			continue
		}
		if row.CallKind != "transact" || row.StateMutability != "nonpayable" {
			t.Fatalf("ListABISchemasByFlavour function = %+v", row)
		}
	}
	// A read-through cache fill must carry the execution metadata too.
	cache = s.shared.cache
	if cache != nil {
		key := ABISchemaKey{FlavourName: testFlavourName, Type: "function", Name: "doThing"}
		cache.InvalidateABISchemas(testFlavourName, "function")
		if _, err := s.Flavour.GetABISchema(ctx, key); err != nil {
			t.Fatalf("GetABISchema function: %v", err)
		}
		txn := cache.memDB().Txn(false)
		raw, err := txn.First(abiSchemasTable, idIndex, schemaRecordKey(key))
		if err != nil || raw == nil {
			t.Fatalf("cached function record missing: %v", err)
		}
		rec := raw.(*abiSchemaRecord)
		if rec.CallKind != "transact" || rec.StateMutability != "nonpayable" {
			t.Fatalf("cached function record = %+v", rec)
		}
		txn.Abort()
	}

	if err := s.Flavour.UpdateABISchemas(ctx, []ABISchema{{
		FlavourName: testFlavourName, Type: "event", Name: "Alpha",
		Data: json.RawMessage(`{"title":"alpha","v":2}`),
	}}); err != nil {
		t.Fatalf("UpdateABISchemas update: %v", err)
	}
	got, err = s.Flavour.GetABISchema(ctx, ABISchemaKey{FlavourName: testFlavourName, Type: "event", Name: "Alpha"})
	if err != nil {
		t.Fatalf("GetABISchema after update: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatalf("decode updated schema: %v", err)
	}
	if decoded["title"] != "alpha" || decoded["v"] != float64(2) {
		t.Fatalf("GetABISchema after update = %s", got)
	}

	if _, err := s.Flavour.GetABISchema(ctx, ABISchemaKey{FlavourName: testFlavourName, Type: "event", Name: "Missing"}); !errors.Is(err, ErrABISchemaNotFound) {
		t.Fatalf("GetABISchema missing error = %v, want ErrABISchemaNotFound", err)
	}
}

func TestABISchemasValidation(t *testing.T) {
	s, ctx := newTestStore(t)
	if err := s.Flavour.Register(ctx, newTestPlugin()); err != nil {
		t.Fatalf("RegisterFlavour: %v", err)
	}

	tests := []struct {
		name   string
		schema ABISchema
	}{
		{"empty flavour", ABISchema{FlavourName: " ", Type: "event", Name: "A", Data: json.RawMessage(`{}`)}},
		{"invalid type", ABISchema{FlavourName: testFlavourName, Type: "method", Name: "A", Data: json.RawMessage(`{}`)}},
		{"empty name", ABISchema{FlavourName: testFlavourName, Type: "event", Name: " ", Data: json.RawMessage(`{}`)}},
		{"empty data", ABISchema{FlavourName: testFlavourName, Type: "event", Name: "A"}},
		{"invalid json", ABISchema{FlavourName: testFlavourName, Type: "event", Name: "A", Data: json.RawMessage(`{`)}},
		{"array data", ABISchema{FlavourName: testFlavourName, Type: "event", Name: "A", Data: json.RawMessage(`[]`)}},
		{"null data", ABISchema{FlavourName: testFlavourName, Type: "event", Name: "A", Data: json.RawMessage(`null`)}},
		{"missing function metadata", ABISchema{FlavourName: testFlavourName, Type: "function", Name: "A", Data: json.RawMessage(`{}`)}},
		{"invalid call kind", ABISchema{FlavourName: testFlavourName, Type: "function", Name: "A", Data: json.RawMessage(`{}`), CallKind: "bogus", StateMutability: "view"}},
		{"invalid state mutability", ABISchema{FlavourName: testFlavourName, Type: "function", Name: "A", Data: json.RawMessage(`{}`), CallKind: "caller", StateMutability: "bogus"}},
		{"mismatched caller and payable", ABISchema{FlavourName: testFlavourName, Type: "function", Name: "A", Data: json.RawMessage(`{}`), CallKind: "caller", StateMutability: "payable"}},
		{"mismatched transact and view", ABISchema{FlavourName: testFlavourName, Type: "function", Name: "A", Data: json.RawMessage(`{}`), CallKind: "transact", StateMutability: "view"}},
		{"event with function metadata", ABISchema{FlavourName: testFlavourName, Type: "event", Name: "A", Data: json.RawMessage(`{}`), CallKind: "caller", StateMutability: "view"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := s.Flavour.UpdateABISchemas(ctx, []ABISchema{tc.schema}); err == nil {
				t.Fatal("UpdateABISchemas succeeded, want validation error")
			}
		})
	}

	if err := s.Flavour.UpdateABISchemas(ctx, []ABISchema{{
		FlavourName: "unknown-flavour", Type: "event", Name: "A", Data: json.RawMessage(`{}`),
	}}); err == nil {
		t.Fatal("UpdateABISchemas with unknown flavour succeeded")
	}

	if _, err := s.Flavour.ListABISchemas(ctx, "", "event"); err == nil {
		t.Fatal("ListABISchemas with empty flavour succeeded")
	}
	if _, err := s.Flavour.ListABISchemas(ctx, testFlavourName, "bogus"); err == nil {
		t.Fatal("ListABISchemas with invalid type succeeded")
	}

	valid := []ABISchema{
		{FlavourName: testFlavourName, Type: "function", Name: "pureFn", Data: json.RawMessage(`{}`), CallKind: "caller", StateMutability: "pure"},
		{FlavourName: testFlavourName, Type: "function", Name: "viewFn", Data: json.RawMessage(`{}`), CallKind: "caller", StateMutability: "view"},
		{FlavourName: testFlavourName, Type: "function", Name: "writeFn", Data: json.RawMessage(`{}`), CallKind: "transact", StateMutability: "nonpayable"},
		{FlavourName: testFlavourName, Type: "function", Name: "payFn", Data: json.RawMessage(`{}`), CallKind: "transact", StateMutability: "payable"},
	}
	if err := s.Flavour.UpdateABISchemas(ctx, valid); err != nil {
		t.Fatalf("UpdateABISchemas with valid execution metadata: %v", err)
	}
	got, err := s.Flavour.ListABISchemas(ctx, testFlavourName, "function")
	if err != nil {
		t.Fatalf("ListABISchemas: %v", err)
	}
	if len(got) != len(valid) {
		t.Fatalf("ListABISchemas returned %d rows, want %d", len(got), len(valid))
	}
	for i := range valid {
		if got[i].CallKind != valid[i].CallKind || got[i].StateMutability != valid[i].StateMutability {
			t.Errorf("row %q metadata = %q/%q, want %q/%q",
				got[i].Name, got[i].CallKind, got[i].StateMutability, valid[i].CallKind, valid[i].StateMutability)
		}
	}
}

func TestABISchemasTransactionRollback(t *testing.T) {
	cache := NewMemoryStore()
	s, ctx := newTestStore(t, withCache(cache))
	if err := s.Flavour.Register(ctx, newTestPlugin()); err != nil {
		t.Fatalf("RegisterFlavour: %v", err)
	}
	key := ABISchemaKey{FlavourName: testFlavourName, Type: "event", Name: "Foo"}
	if err := s.Flavour.UpdateABISchemas(ctx, []ABISchema{{
		FlavourName: testFlavourName, Type: "event", Name: "Foo", Data: json.RawMessage(`{"v":1}`),
	}}); err != nil {
		t.Fatalf("initial UpdateABISchemas: %v", err)
	}
	if _, err := s.Flavour.GetABISchema(ctx, key); err != nil {
		t.Fatalf("GetABISchema: %v", err)
	}

	err := s.Flavour.UpdateABISchemas(ctx, []ABISchema{
		{FlavourName: testFlavourName, Type: "event", Name: "Foo", Data: json.RawMessage(`{"v":2}`)},
		{FlavourName: "unknown-flavour", Type: "event", Name: "Bar", Data: json.RawMessage(`{"v":3}`)},
	})
	if err == nil {
		t.Fatal("UpdateABISchemas with partial invalid flavour succeeded")
	}

	// Cache still holds the pre-transaction value.
	got, err := s.Flavour.GetABISchema(ctx, key)
	if err != nil {
		t.Fatalf("GetABISchema after rollback: %v", err)
	}
	if string(got) != `{"v": 1}` {
		t.Fatalf("cached data after rollback = %s, want v=1", got)
	}
	// Database also rolled back the first row.
	var raw string
	if err := poolOf(t, s).QueryRow(ctx,
		`SELECT data::text FROM blockchain.flavour_abi_schemas
		 WHERE flavour = $1 AND type = 'event' AND name = 'Foo'`, testFlavourName,
	).Scan(&raw); err != nil {
		t.Fatalf("query raw schema: %v", err)
	}
	if !strings.Contains(raw, `"v": 1`) {
		t.Fatalf("database data after rollback = %s, want v=1", raw)
	}
	if _, ok := cache.GetABISchema(key); !ok {
		t.Fatal("cache entry was dropped by rolled-back update")
	}
}

func TestStoreCachingReadThrough(t *testing.T) {
	cache := NewMemoryStore()
	s, ctx := newTestStore(t, withCache(cache))
	if err := s.Flavour.Register(ctx, newTestPlugin()); err != nil {
		t.Fatalf("RegisterFlavour: %v", err)
	}
	if err := s.Flavour.UpdateABISchemas(ctx, []ABISchema{
		{FlavourName: testFlavourName, Type: "event", Name: "Foo", Data: json.RawMessage(`{"v":1}`)},
		{FlavourName: testFlavourName, Type: "event", Name: "Bar", Data: json.RawMessage(`{"v":1}`)},
	}); err != nil {
		t.Fatalf("UpdateABISchemas: %v", err)
	}

	fooKey := ABISchemaKey{FlavourName: testFlavourName, Type: "event", Name: "Foo"}
	if _, ok := cache.GetABISchema(fooKey); ok {
		t.Fatal("cache populated before commit invalidation was observed")
	}
	if got, err := s.Flavour.GetABISchema(ctx, fooKey); err != nil || string(got) != `{"v": 1}` {
		t.Fatalf("GetABISchema miss = %s, %v", got, err)
	}
	if _, ok := cache.GetABISchema(fooKey); !ok {
		t.Fatal("GetABISchema did not populate cache")
	}

	// Change DB behind the cache; the cached value must be returned.
	if _, err := poolOf(t, s).Exec(ctx,
		`UPDATE blockchain.flavour_abi_schemas SET data = '{"v":2}'::jsonb
		 WHERE flavour = $1 AND type = 'event' AND name = 'Foo'`, testFlavourName,
	); err != nil {
		t.Fatalf("direct update: %v", err)
	}
	got, err := s.Flavour.GetABISchema(ctx, fooKey)
	if err != nil || string(got) != `{"v": 1}` {
		t.Fatalf("GetABISchema cache hit = %s, %v; want v=1", got, err)
	}

	cache.InvalidateABISchemas(testFlavourName, "event")
	got, err = s.Flavour.GetABISchema(ctx, fooKey)
	if err != nil || string(got) != `{"v": 2}` {
		t.Fatalf("GetABISchema after invalidation = %s, %v; want v=2", got, err)
	}

	// List misses until it has loaded the complete group, then serves from cache.
	rows, err := s.Flavour.ListABISchemas(ctx, testFlavourName, "event")
	if err != nil || len(rows) != 2 {
		t.Fatalf("ListABISchemas = %+v, %v", rows, err)
	}
	if _, ok := cache.GetABISchemas(testFlavourName, "event"); !ok {
		t.Fatal("ListABISchemas did not populate complete group cache")
	}
	if _, err := poolOf(t, s).Exec(ctx,
		`UPDATE blockchain.flavour_abi_schemas SET data = '{"v":9}'::jsonb
		 WHERE flavour = $1 AND type = 'event' AND name = 'Bar'`, testFlavourName,
	); err != nil {
		t.Fatalf("direct update Bar: %v", err)
	}
	rows, err = s.Flavour.ListABISchemas(ctx, testFlavourName, "event")
	if err != nil {
		t.Fatalf("ListABISchemas cached: %v", err)
	}
	var barData string
	for _, row := range rows {
		if row.Name == "Bar" {
			barData = string(row.Data)
		}
	}
	if !strings.Contains(barData, `"v": 1`) {
		t.Fatalf("ListABISchemas did not serve cached Bar: %s", barData)
	}

	// A later write invalidates the group so the next List sees fresh data.
	if err := s.Flavour.UpdateABISchemas(ctx, []ABISchema{{
		FlavourName: testFlavourName, Type: "event", Name: "Foo", Data: json.RawMessage(`{"v":3}`),
	}}); err != nil {
		t.Fatalf("UpdateABISchemas after cache: %v", err)
	}
	rows, err = s.Flavour.ListABISchemas(ctx, testFlavourName, "event")
	if err != nil {
		t.Fatalf("ListABISchemas after update: %v", err)
	}
	for _, row := range rows {
		if row.Name == "Foo" && !strings.Contains(string(row.Data), `"v": 3`) {
			t.Fatalf("Foo data = %s, want v=3", row.Data)
		}
		if row.Name == "Bar" && !strings.Contains(string(row.Data), `"v": 9`) {
			t.Fatalf("Bar data = %s, want v=9", row.Data)
		}
	}
}

func TestStoreCacheBypassInTransaction(t *testing.T) {
	cache := NewMemoryStore()
	s, ctx := newTestStore(t, withCache(cache))
	if err := s.Flavour.Register(ctx, newTestPlugin()); err != nil {
		t.Fatalf("RegisterFlavour: %v", err)
	}
	key := ABISchemaKey{FlavourName: testFlavourName, Type: "event", Name: "Foo"}
	if err := s.Flavour.UpdateABISchemas(ctx, []ABISchema{{
		FlavourName: testFlavourName, Type: "event", Name: "Foo", Data: json.RawMessage(`{"v":1}`),
	}}); err != nil {
		t.Fatalf("initial UpdateABISchemas: %v", err)
	}
	if _, err := s.Flavour.GetABISchema(ctx, key); err != nil {
		t.Fatalf("GetABISchema: %v", err)
	}

	rollbackErr := errors.New("rollback")
	err := s.WithTx(ctx, func(tx *Store) error {
		if err := tx.Flavour.UpdateABISchemas(ctx, []ABISchema{{
			FlavourName: testFlavourName, Type: "event", Name: "Foo", Data: json.RawMessage(`{"v":2}`),
		}}); err != nil {
			return err
		}
		got, err := tx.Flavour.GetABISchema(ctx, key)
		if err != nil {
			return err
		}
		if string(got) != `{"v": 2}` {
			return fmt.Errorf("tx read = %s, want v=2", got)
		}
		return rollbackErr
	})
	if !errors.Is(err, rollbackErr) {
		t.Fatalf("WithTx error = %v, want rollbackErr", err)
	}
	got, err := s.Flavour.GetABISchema(ctx, key)
	if err != nil || string(got) != `{"v": 1}` {
		t.Fatalf("root GetABISchema after rollback = %s, %v; want cached v=1", got, err)
	}
	var raw string
	if err := poolOf(t, s).QueryRow(ctx,
		`SELECT data::text FROM blockchain.flavour_abi_schemas
		 WHERE flavour = $1 AND type = 'event' AND name = 'Foo'`, testFlavourName,
	).Scan(&raw); err != nil {
		t.Fatalf("raw query: %v", err)
	}
	if !strings.Contains(raw, `"v": 1`) {
		t.Fatalf("DB after rollback = %s, want v=1", raw)
	}

	if err := s.WithTx(ctx, func(tx *Store) error {
		if err := tx.Flavour.UpdateABISchemas(ctx, []ABISchema{{
			FlavourName: testFlavourName, Type: "event", Name: "Foo", Data: json.RawMessage(`{"v":3}`),
		}}); err != nil {
			return err
		}
		got, err := tx.Flavour.GetABISchema(ctx, key)
		if err != nil {
			return err
		}
		if string(got) != `{"v": 3}` {
			return fmt.Errorf("tx read = %s, want v=3", got)
		}
		return nil
	}); err != nil {
		t.Fatalf("successful WithTx: %v", err)
	}
	if _, ok := cache.GetABISchema(key); ok {
		t.Fatal("cache was not invalidated after transaction commit")
	}
	got, err = s.Flavour.GetABISchema(ctx, key)
	if err != nil || string(got) != `{"v": 3}` {
		t.Fatalf("root GetABISchema after commit = %s, %v; want v=3", got, err)
	}
}

func TestPing(t *testing.T) {
	s, ctx := newTestStore(t)
	if err := s.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Ping(ctx); err == nil {
		t.Fatal("Ping after Close succeeded, want error")
	}
}

func TestStoreConcurrentAccessAndClose(t *testing.T) {
	cache := NewMemoryStore()
	s, ctx := newTestStore(t, withCache(cache))
	if err := s.Flavour.Register(ctx, newTestPlugin()); err != nil {
		t.Fatalf("RegisterFlavour: %v", err)
	}
	if err := s.Flavour.UpdateABISchemas(ctx, []ABISchema{{
		FlavourName: testFlavourName, Type: "event", Name: "EventA", Data: json.RawMessage(`{"v":0}`),
	}}); err != nil {
		t.Fatalf("initial UpdateABISchemas: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			key := ABISchemaKey{FlavourName: testFlavourName, Type: "event", Name: "EventA"}
			for i := 0; i < 10; i++ {
				switch (g + i) % 3 {
				case 0:
					if err := s.Flavour.UpdateABISchemas(ctx, []ABISchema{{
						FlavourName: testFlavourName, Type: "event", Name: "EventA",
						Data: json.RawMessage(fmt.Sprintf(`{"v":%d}`, g*100+i)),
					}}); err != nil {
						errCh <- err
						return
					}
				case 1:
					if _, err := s.Flavour.GetABISchema(ctx, key); err != nil {
						errCh <- err
						return
					}
				case 2:
					if _, err := s.Flavour.ListABISchemas(ctx, testFlavourName, "event"); err != nil {
						errCh <- err
						return
					}
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent access error: %v", err)
	}

	// Close is idempotent and safe concurrently.
	closeErr := make(chan error, 5)
	for i := 0; i < 5; i++ {
		go func() { closeErr <- s.Close() }()
	}
	for i := 0; i < 5; i++ {
		if err := <-closeErr; err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := s.WithTx(ctx, func(*Store) error { return nil }); err == nil {
		t.Fatal("WithTx after Close succeeded, want error")
	}
}

func TestCloseWaitsForInFlightOperation(t *testing.T) {
	s, ctx := newTestStore(t)
	q := &blockingGetABIQuerier{started: make(chan struct{}), release: make(chan struct{})}
	s.q = q
	s.initServices()
	key := ABISchemaKey{FlavourName: "flav", Type: "event", Name: "A"}

	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(q.release) }) }
	defer release()

	opDone := make(chan error, 1)
	go func() {
		_, err := s.Flavour.GetABISchema(ctx, key)
		opDone <- err
	}()
	<-q.started

	closeDone := make(chan error, 1)
	go func() { closeDone <- s.Close() }()

	// Wait until Close has marked the store closed and is draining.
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.shared.mu.Lock()
		closed := s.shared.closed
		s.shared.mu.Unlock()
		if closed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Close did not mark store closed")
		}
		time.Sleep(time.Millisecond)
	}

	// New operations must be rejected while Close is draining.
	if _, err := s.Flavour.GetABISchema(ctx, key); err == nil {
		t.Fatal("GetABISchema during Close succeeded, want error")
	}
	select {
	case <-closeDone:
		t.Fatal("Close returned before in-flight operation finished")
	default:
	}

	release()
	if err := <-opDone; err != nil {
		t.Fatalf("in-flight GetABISchema: %v", err)
	}
	if err := <-closeDone; err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestCloseTransactionScopedStore(t *testing.T) {
	s, ctx := newTestStore(t)
	err := s.WithTx(ctx, func(tx *Store) error {
		return tx.Close()
	})
	if err == nil {
		t.Fatal("Close on transaction-scoped store succeeded, want error")
	}
}

func TestWithTxPanicRollsBack(t *testing.T) {
	s, ctx := newTestStore(t, func(cfg *Config) { cfg.MaxConns = 1 })
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("WithTx callback did not panic")
			}
		}()
		_ = s.WithTx(ctx, func(tx *Store) error {
			if err := tx.Flavour.Register(ctx, newTestPlugin()); err != nil {
				return err
			}
			panic("boom")
		})
	}()

	var count int
	if err := poolOf(t, s).QueryRow(ctx,
		`SELECT count(*) FROM blockchain.glint_flavours`,
	).Scan(&count); err != nil {
		t.Fatalf("count flavours: %v", err)
	}
	if count != 0 {
		t.Fatalf("flavour count = %d after panic, want 0 (transaction was not rolled back)", count)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.Ping(pingCtx); err != nil {
		t.Fatalf("Ping after WithTx panic: %v (connection leaked?)", err)
	}
}

func TestIngestGetFlavourAndLatestBlock(t *testing.T) {
	s, ctx := newTestStore(t)
	flavourID, contractID := setupFlavourAndContract(t, ctx, s)

	flavour, err := s.Ingest.GetFlavour(ctx, contractID)
	if err != nil || flavour.FlavourID != flavourID || flavour.FlavourName != testFlavourName {
		t.Fatalf("GetFlavour = %+v, %v", flavour, err)
	}
	unknown := uuid.New()
	if _, err := s.Ingest.GetFlavour(ctx, unknown); !errors.Is(err, ErrFlavourNotFound) {
		t.Fatalf("GetFlavour(unknown) error = %v", err)
	}

	want := func(block int64) {
		t.Helper()
		got, err := s.Ingest.GetLatestBlock(ctx, contractID)
		if err != nil || got != block {
			t.Fatalf("GetLatestBlock = %d, %v; want %d", got, err, block)
		}
	}
	if _, err := s.Ingest.GetLatestBlock(ctx, contractID); !errors.Is(err, blockchain.ErrBlockNotFound) {
		t.Fatalf("GetLatestBlock with nothing recorded: error = %v", err)
	}
	if _, err := poolOf(t, s).Exec(ctx,
		`UPDATE blockchain.contracts SET deployed_block = 20 WHERE id = $1`, contractID); err != nil {
		t.Fatalf("set deployed_block: %v", err)
	}
	want(19)
	// The event is in block 42, which may be only partly saved.
	if _, err := s.Event.InsertEvent(ctx, testEvent(contractID, flavourID, 0)); err != nil {
		t.Fatalf("InsertEvent: %v", err)
	}
	want(41)
	if err := s.Ingest.AdvanceCursor(ctx, contractID, "main", 50, testBlockHash); err != nil {
		t.Fatalf("AdvanceCursor: %v", err)
	}
	want(50)
}
