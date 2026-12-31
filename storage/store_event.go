// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/storage/internal/queries"
)

type eventService struct{ client *Store }

func (s *eventService) InsertEvent(ctx context.Context, e *blockchain.DecodedEvent) (int64, error) {
	return s.client.insertEvent(ctx, e)
}

// InsertEvent inserts a decoded event row idempotently and returns its id.
// Returns blockchain.ErrEventAlreadyIngested when the row already exists.
func (s *Store) insertEvent(ctx context.Context, e *blockchain.DecodedEvent) (int64, error) {
	if err := s.acquire(); err != nil {
		return 0, err
	}
	defer s.release()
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
