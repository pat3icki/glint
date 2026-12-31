// SPDX-License-Identifier: MIT

package storage_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/storage"
	"github.com/pat3icki/glint/tests"
)

// Live storage service tests run for every flavour in tests.AllFlavours().
func TestLiveStoreServices(t *testing.T) {
	tests.ForEachFlavour(t, func(t *testing.T, f *tests.LiveFixture) {
		ctx := context.Background()
		s := f.Store
		p := f.Plugin

		details, err := s.Flavour.Get(ctx, p.FlavourName())
		if err != nil {
			t.Fatalf("Flavour.Get: %v", err)
		}
		if details.FlavourID == "" || details.DisplayName != p.DisplayName() {
			t.Errorf("Flavour.Get = %+v, want non-empty ID and display name %q", details, p.DisplayName())
		}
		list, err := s.Flavour.List(ctx)
		if err != nil {
			t.Fatalf("Flavour.List: %v", err)
		}
		found := false
		for _, d := range list {
			if d.FlavourName == p.FlavourName() && d.FlavourID == details.FlavourID {
				found = true
			}
		}
		if !found {
			t.Errorf("Flavour.List = %+v, want %q", list, p.FlavourName())
		}
		byAddr, err := s.Flavour.GetByContractAddress(ctx, p.Network(), strings.ToLower(p.Address().Hex()))
		if err != nil || byAddr.FlavourID != details.FlavourID {
			t.Fatalf("Flavour.GetByContractAddress = %+v, %v; want %s", byAddr, err, details.FlavourID)
		}

		schemas, err := s.Flavour.ListABISchemasByFlavour(ctx, p.FlavourName())
		if err != nil {
			t.Fatalf("ListABISchemasByFlavour: %v", err)
		}
		if len(schemas) == 0 {
			t.Fatal("no ABI schemas registered")
		}
		first := schemas[0]
		data, err := s.Flavour.GetABISchema(ctx, storage.ABISchemaKey{
			FlavourName: first.FlavourName, Type: first.Type, Name: first.Name,
		})
		if err != nil || len(data) == 0 {
			t.Fatalf("GetABISchema(%s/%s/%s) = %s, %v", first.FlavourName, first.Type, first.Name, data, err)
		}

		ingestFlavour, err := s.Ingest.GetFlavour(ctx, p.ContractID())
		if err != nil || ingestFlavour.FlavourID != details.FlavourID {
			t.Fatalf("Ingest.GetFlavour = %+v, %v; want %s", ingestFlavour, err, details.FlavourID)
		}
		if _, _, err := s.Ingest.GetCursor(ctx, p.ContractID(), "live-storage-test"); !errors.Is(err, blockchain.ErrCursorNotFound) {
			t.Errorf("Ingest.GetCursor before ingest = %v, want ErrCursorNotFound", err)
		}

		events := p.EventTypes()
		entities := p.EntityTypes()
		if len(events) == 0 || len(entities) == 0 {
			t.Fatalf("flavour %s must declare event and entity types", p.FlavourName())
		}
		ev := &blockchain.DecodedEvent{
			ContractID:    p.ContractID(),
			FlavourID:     details.FlavourID,
			EventType:     events[0].Name,
			SchemaVersion: events[0].SchemaVersion,
			TxHash:        "0x" + strings.Repeat("ab", 32),
			LogIndex:      0,
			BlockNumber:   1,
			BlockHash:     "0x" + strings.Repeat("cd", 32),
			Emitter:       strings.ToLower(p.Address().Hex()),
			Topics:        []string{"0x" + strings.Repeat("ef", 32)},
			Data:          json.RawMessage(`{}`),
		}
		mutation := blockchain.EntityMutation{
			Op:            blockchain.OpUpsert,
			ContractID:    p.ContractID(),
			FlavourID:     details.FlavourID,
			EntityType:    entities[0].Name,
			EntityKey:     "live-storage-test",
			State:         json.RawMessage(`{"live":true}`),
			SchemaVersion: entities[0].SchemaVersion,
		}
		eventID, err := s.Ingest.SaveEvent(ctx, ev, []blockchain.EntityMutation{mutation})
		if err != nil {
			t.Fatalf("Ingest.SaveEvent: %v", err)
		}
		if eventID <= 0 {
			t.Errorf("SaveEvent id = %d, want positive", eventID)
		}
		if _, err := s.Event.InsertEvent(ctx, ev); !errors.Is(err, blockchain.ErrEventAlreadyIngested) {
			t.Errorf("duplicate InsertEvent error = %v, want ErrEventAlreadyIngested", err)
		}
		snapshot, err := s.Entity.GetEntity(ctx, blockchain.EntityRef{
			ContractID: p.ContractID(), EntityType: entities[0].Name, EntityKey: "live-storage-test",
		})
		if err != nil {
			t.Fatalf("Entity.GetEntity: %v", err)
		}
		var state map[string]any
		if err := json.Unmarshal(snapshot.State, &state); err != nil {
			t.Fatalf("decode entity state: %v", err)
		}
		if snapshot.LastEventID != eventID || state["live"] != true {
			t.Errorf("entity snapshot = %+v, want event id %d and live=true", snapshot, eventID)
		}

		// WithTx rolls back writes when the callback returns an error.
		sentinel := errors.New("rollback")
		rollbackKey := "live-storage-rollback-" + uuid.NewString()
		if err := s.WithTx(ctx, func(tx *storage.Store) error {
			if err := tx.Entity.UpsertEntity(ctx, &blockchain.EntityMutation{
				Op:            blockchain.OpUpsert,
				ContractID:    p.ContractID(),
				FlavourID:     details.FlavourID,
				EntityType:    entities[0].Name,
				EntityKey:     rollbackKey,
				State:         json.RawMessage(`{}`),
				SchemaVersion: entities[0].SchemaVersion,
			}); err != nil {
				return err
			}
			return sentinel
		}); !errors.Is(err, sentinel) {
			t.Fatalf("WithTx rollback error = %v, want %v", err, sentinel)
		}
		_, err = s.Entity.GetEntity(ctx, blockchain.EntityRef{
			ContractID: p.ContractID(), EntityType: entities[0].Name, EntityKey: rollbackKey,
		})
		if err == nil {
			t.Error("entity from rolled-back transaction was committed")
		}
	})
}
