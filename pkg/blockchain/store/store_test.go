// SPDX-License-Identifier: MIT

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	gethtypes "github.com/ethereum/go-ethereum/core/types"

	"github.com/pat3icki/glint/pkg/blockchain"
)

type testPlugin struct{}

func (testPlugin) FlavourKey() string  { return "test-flavour" }
func (testPlugin) DisplayName() string { return "Test Flavour" }
func (testPlugin) Description() string { return "a plugin used by store tests" }
func (testPlugin) SchemaVersion() int  { return 1 }
func (testPlugin) ConfigSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object"}`)
}
func (testPlugin) Address() common.Address { return common.Address{} }
func (testPlugin) ABI() abi.ABI            { return abi.ABI{} }
func (testPlugin) EventTypes() []blockchain.EventType {
	return []blockchain.EventType{{
		Name:          "TestEvent",
		Category:      "test",
		Topic0:        "0x1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef",
		DataSchema:    json.RawMessage(`{"type":"object"}`),
		SchemaVersion: 1,
	}}
}
func (testPlugin) EntityTypes() []blockchain.EntityType {
	return []blockchain.EntityType{{
		Name:          "thing",
		StateSchema:   json.RawMessage(`{"type":"object"}`),
		SchemaVersion: 1,
	}}
}
func (testPlugin) DecodeEvent(context.Context, gethtypes.Log) (*blockchain.DecodedEvent, error) {
	return nil, nil
}
func (testPlugin) Project(context.Context, *blockchain.DecodedEvent) ([]blockchain.EntityMutation, error) {
	return nil, nil
}
func (testPlugin) Call(string, any) ([]byte, error) { return nil, nil }

func newTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	ctx := context.Background()
	s, err := New(ctx, fmt.Sprintf("file:store_test_%d?mode=memory&cache=shared", time.Now().UnixNano()))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, ctx
}

// seedContract inserts the minimal parent rows required by the event/entity
// foreign keys. This is test-only setup; production SQL lives in the queries package.
func seedContract(t *testing.T, s *Store, ctx context.Context, flavourID string) string {
	t.Helper()
	const issuerID, contractID = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	stmts := []string{
		`INSERT INTO issuers (id, email, password_hash, organization_name) VALUES ('` + issuerID + `', 'a@example.com', 'hash', 'Acme')`,
		`INSERT INTO blockchain_contracts (id, issuer_id, flavour_id, name, evm_network, evm_contract_address)
		 VALUES ('` + contractID + `', '` + issuerID + `', '` + flavourID + `', 'test', 'local', '0x0000000000000000000000000000000000000001')`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	return contractID
}

func TestStoreLifecycle(t *testing.T) {
	s, ctx := newTestStore(t)

	if err := s.WithTx(ctx, func(tx *Store) error {
		return tx.SetActor(ctx, "test-suite")
	}); err != nil {
		t.Fatalf("SetActor: %v", err)
	}
	if err := s.SeedFlavour(ctx, testPlugin{}); err != nil {
		t.Fatalf("SeedFlavour: %v", err)
	}

	var flavourID string
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM blockchain_glint_flavours WHERE flavour_key = ?`, "test-flavour").Scan(&flavourID); err != nil {
		t.Fatalf("lookup flavour: %v", err)
	}
	contractID := seedContract(t, s, ctx, flavourID)

	// Verify the audit trigger recorded the flavour CREATE with the actor.
	var action, actor string
	if err := s.db.QueryRowContext(ctx,
		`SELECT action, COALESCE(changed_by,'') FROM audit_logs WHERE table_name = 'blockchain_glint_flavours'`,
	).Scan(&action, &actor); err != nil {
		t.Fatalf("audit log: %v", err)
	}
	if action != "CREATE" || actor != "test-suite" {
		t.Fatalf("audit log = (%q, %q), want (CREATE, test-suite)", action, actor)
	}

	event := &blockchain.DecodedEvent{
		ContractID:     contractID,
		FlavourID:      flavourID,
		EventType:      "TestEvent",
		SchemaVersion:  1,
		TxHash:         "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		LogIndex:       3,
		BlockNumber:    42,
		BlockHash:      "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		BlockTimestamp: time.Unix(1700000000, 0).UTC(),
		Emitter:        "0x0000000000000000000000000000000000000001",
		Topics:         []string{"0x1234"},
		Data:           json.RawMessage(`{"value":1}`),
	}

	var eventID int64
	if err := s.WithTx(ctx, func(tx *Store) error {
		var err error
		eventID, err = tx.InsertEvent(ctx, event)
		return err
	}); err != nil {
		t.Fatalf("InsertEvent: %v", err)
	}
	if eventID <= 0 {
		t.Fatalf("InsertEvent id = %d, want > 0", eventID)
	}

	if _, err := s.InsertEvent(ctx, event); !errors.Is(err, blockchain.ErrEventAlreadyIngested) {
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
	if err := s.UpsertEntity(ctx, mutation); err != nil {
		t.Fatalf("UpsertEntity: %v", err)
	}
	snap, err := s.GetEntity(ctx, blockchain.EntityRef{ContractID: contractID, EntityType: "thing", EntityKey: "key-1"})
	if err != nil {
		t.Fatalf("GetEntity: %v", err)
	}
	if string(snap.State) != `{"n":1}` || snap.LastEventID != eventID || snap.LastBlock != 42 {
		t.Fatalf("GetEntity = %+v", snap)
	}

	mutation.Op = blockchain.OpDelete
	if err := s.UpsertEntity(ctx, mutation); err != nil {
		t.Fatalf("DeleteEntity: %v", err)
	}
	if _, err := s.GetEntity(ctx, blockchain.EntityRef{ContractID: contractID, EntityType: "thing", EntityKey: "key-1"}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetEntity after delete error = %v, want sql.ErrNoRows", err)
	}

	if _, _, err := s.GetCursor(ctx, contractID, "main"); !errors.Is(err, blockchain.ErrCursorNotFound) {
		t.Fatalf("GetCursor (missing) error = %v, want ErrCursorNotFound", err)
	}
	if err := s.AdvanceCursor(ctx, contractID, "main", 42, event.BlockHash); err != nil {
		t.Fatalf("AdvanceCursor: %v", err)
	}
	block, hash, err := s.GetCursor(ctx, contractID, "main")
	if err != nil || block != 42 || hash != event.BlockHash {
		t.Fatalf("GetCursor = (%d, %q, %v)", block, hash, err)
	}
	if err := s.AdvanceCursor(ctx, contractID, "main", 100, ""); err != nil {
		t.Fatalf("AdvanceCursor (update): %v", err)
	}
	block, hash, err = s.GetCursor(ctx, contractID, "main")
	if err != nil || block != 100 || hash != "" {
		t.Fatalf("GetCursor after update = (%d, %q, %v)", block, hash, err)
	}
}
