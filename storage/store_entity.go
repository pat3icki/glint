// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/storage/internal/queries"
)

type entityService struct{ client *Store }

func (s *entityService) UpsertEntity(ctx context.Context, m *blockchain.EntityMutation) error {
	return s.client.upsertEntity(ctx, m)
}

func (s *entityService) GetEntity(ctx context.Context, ref blockchain.EntityRef) (*blockchain.EntitySnapshot, error) {
	return s.client.getEntity(ctx, ref)
}

// UpsertEntity applies a single EntityMutation.
func (s *Store) upsertEntity(ctx context.Context, m *blockchain.EntityMutation) error {
	if err := s.acquire(); err != nil {
		return err
	}
	defer s.release()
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
	if err := s.acquire(); err != nil {
		return nil, err
	}
	defer s.release()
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
