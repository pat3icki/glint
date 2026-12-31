// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/storage/internal/queries"
)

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

// getFlavourByContractID returns the flavour details for a contract ID.
// Returns ErrFlavourNotFound when no flavour exists for the contract.
func (s *Store) getFlavourByContractID(ctx context.Context, contractID uuid.UUID) (*FlavourDetails, error) {
	if err := s.acquire(); err != nil {
		return nil, err
	}
	defer s.release()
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
	return flavourDetailsFromRow(row.ID, row.FlavourName, row.DisplayName, row.Description, row.Abi, row.ConfigSchema, row.SchemaVersion, row.IsActive, row.Network, row.ChainID), nil
}

// getLatestBlock returns the last block already covered for the contract.
// Returns blockchain.ErrBlockNotFound when no block has been ingested yet.
func (s *Store) getLatestBlock(ctx context.Context, contractID uuid.UUID) (int64, error) {
	if err := s.acquire(); err != nil {
		return 0, err
	}
	defer s.release()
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

// SaveEvent inserts an event and applies its entity mutations atomically.
func (s *Store) saveEvent(ctx context.Context, e *blockchain.DecodedEvent, mutations []blockchain.EntityMutation) (int64, error) {
	if err := s.acquire(); err != nil {
		return 0, err
	}
	defer s.release()
	if e == nil {
		return 0, errors.New("storage: nil decoded event")
	}
	if s.tx == nil {
		var eventID int64
		err := s.withTxLocked(ctx, func(tx *Store) error {
			var err error
			eventID, err = tx.saveEventLocked(ctx, e, mutations)
			return err
		})
		if err != nil {
			return 0, err
		}
		return eventID, nil
	}
	return s.saveEventLocked(ctx, e, mutations)
}

func (s *Store) saveEventLocked(ctx context.Context, e *blockchain.DecodedEvent, mutations []blockchain.EntityMutation) (int64, error) {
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

// AdvanceCursor upserts the ingestion cursor for a contract+indexer pair.
func (s *Store) advanceCursor(ctx context.Context, contractID uuid.UUID, indexerName string, blockNumber int64, blockHash string) error {
	if err := s.acquire(); err != nil {
		return err
	}
	defer s.release()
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
	if err := s.acquire(); err != nil {
		return 0, "", err
	}
	defer s.release()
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
