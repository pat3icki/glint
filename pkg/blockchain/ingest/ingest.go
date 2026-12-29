// SPDX-License-Identifier: MIT

// Package ingest implements the ordered, per-event pipeline that drives the
// blockchain indexer loop.
//
// Pipeline per log (in order):
//  1. Decode  — plugin.DecodeEvent; poisoned logs are logged and skipped.
//  2. Project — plugin.Project → []EntityMutation.
//  3. Save    — store.SaveEvent atomically inserts the event and applies
//     entity mutations; already-ingested logs are skipped.
//  4. Advance — store.AdvanceCursor after the batch commits.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"sort"
	"sync"
	"time"

	ethereum "github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"

	"github.com/pat3icki/glint/pkg/blockchain"
)

// Store is the persistence boundary used by Indexer. storage.IngestService implements it.
type Store interface {
	GetCursor(ctx context.Context, contractID, indexerName string) (int64, string, error)
	AdvanceCursor(ctx context.Context, contractID, indexerName string, blockNumber int64, blockHash string) error
	SaveEvent(ctx context.Context, event *blockchain.DecodedEvent, mutations []blockchain.EntityMutation) (int64, error)
}

type rpcClient interface {
	HeaderByNumber(ctx context.Context, number *big.Int) (*ethtypes.Header, error)
	FilterLogs(ctx context.Context, q ethereum.FilterQuery) ([]ethtypes.Log, error)
}

// Config holds per-run configuration for the indexer.
type Config struct {
	// ContractID is the UUID of the blockchain.contracts row being indexed.
	ContractID string
	// FlavourID is the UUID of the blockchain.glint_flavours row.
	FlavourID string
	// ContractAddress is the EVM address of the contract being watched.
	ContractAddress string
	// IndexerName identifies this indexer instance (used as cursor key).
	IndexerName string
	// StartBlock is the block to start from if no cursor exists.
	StartBlock int64
	// BlockBatchSize is the number of blocks fetched per FilterLogs call.
	// Defaults to 2000 if zero.
	BlockBatchSize int64
}

// Indexer runs the ingest pipeline for a single contract.
type Indexer struct {
	cfg    Config
	plugin blockchain.Plugin
	client rpcClient
	store  Store

	// mu guards status. RunOnce is the only writer; Status and the manager
	// may read concurrently.
	mu     sync.Mutex
	status Status
}

// New creates a new Indexer backed by the given Ethereum client.
func New(cfg Config, p blockchain.Plugin, c *ethclient.Client, s Store) *Indexer {
	return newIndexer(cfg, p, c, s)
}

func newIndexer(cfg Config, p blockchain.Plugin, c rpcClient, s Store) *Indexer {
	if cfg.BlockBatchSize == 0 {
		cfg.BlockBatchSize = 2000
	}
	return &Indexer{
		cfg:    cfg,
		plugin: p,
		client: c,
		store:  s,
		status: Status{
			Key:         indexerKey(cfg.ContractID, cfg.IndexerName),
			ContractID:  cfg.ContractID,
			IndexerName: cfg.IndexerName,
			State:       StateIdle,
		},
	}
}

// indexerKey returns the stable identity of an indexer. The manager uses it
// as map key; it is also reported in Status.Key.
func indexerKey(contractID, indexerName string) string {
	return contractID + "/" + indexerName
}

// Key returns the indexer identity: "<contract_id>/<indexer_name>".
func (idx *Indexer) Key() string {
	return indexerKey(idx.cfg.ContractID, idx.cfg.IndexerName)
}

// Config returns a copy of the indexer's configuration.
func (idx *Indexer) Config() Config { return idx.cfg }

// Status returns a snapshot of the indexer's process state. It is safe to
// call while RunOnce is executing.
func (idx *Indexer) Status() Status {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	return idx.status
}

// beginRun records the start of a run.
func (idx *Indexer) beginRun() {
	now := time.Now()
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.status.State = StateRunning
	idx.status.Runs++
	idx.status.LastRunAt = now
}

// endRun records the outcome of a run. A cancelled context is a shutdown,
// not a failure, so it does not count towards ConsecutiveFails.
func (idx *Indexer) endRun(err error) {
	now := time.Now()
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if err == nil {
		idx.status.State = StateIdle
		idx.status.LastSuccessAt = now
		idx.status.LastError = ""
		idx.status.ConsecutiveFails = 0
		return
	}
	idx.status.LastError = err.Error()
	if errors.Is(err, context.Canceled) {
		idx.status.State = StateStopped
		return
	}
	idx.status.State = StateBackoff
	idx.status.ConsecutiveFails++
}

// observeCursor records the latest committed cursor block.
func (idx *Indexer) observeCursor(block int64, hash string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if block >= idx.status.LastBlock {
		idx.status.LastBlock = block
		idx.status.LastBlockHash = hash
	}
}

// RunOnce fetches all new logs up to the current chain head and processes them.
// It is safe to call repeatedly (poll-based indexing). The indexer's Status
// reflects the run while it executes and its outcome afterwards.
func (idx *Indexer) RunOnce(ctx context.Context) error {
	idx.beginRun()
	err := idx.runOnce(ctx)
	idx.endRun(err)
	return err
}

func (idx *Indexer) runOnce(ctx context.Context) error {
	cursorBlock := int64(-1)
	cursorHash := ""
	var err error
	cursorBlock, cursorHash, err = idx.store.GetCursor(ctx, idx.cfg.ContractID, idx.cfg.IndexerName)
	if err != nil {
		if !errors.Is(err, blockchain.ErrCursorNotFound) {
			return fmt.Errorf("ingest: GetCursor: %w", err)
		}
		cursorBlock = idx.cfg.StartBlock - 1
	} else {
		idx.observeCursor(cursorBlock, cursorHash)
	}
	fromBlock := cursorBlock + 1 // resume from the block after the last processed one

	header, err := idx.client.HeaderByNumber(ctx, nil)
	if err != nil {
		return fmt.Errorf("ingest: HeaderByNumber: %w", err)
	}
	latestBlock := header.Number.Int64()
	if fromBlock > latestBlock {
		slog.Debug("ingest: nothing to do", "contract", idx.cfg.ContractID, "from", fromBlock, "latest", latestBlock)
		return nil
	}

	addr := common.HexToAddress(idx.cfg.ContractAddress)
	var toBlock int64

	for fromBlock <= latestBlock {
		toBlock = fromBlock + idx.cfg.BlockBatchSize - 1
		if toBlock > latestBlock {
			toBlock = latestBlock
		}

		q := ethereum.FilterQuery{
			FromBlock: big.NewInt(fromBlock),
			ToBlock:   big.NewInt(toBlock),
			Addresses: []common.Address{addr},
		}
		logs, err := idx.client.FilterLogs(ctx, q)
		if err != nil {
			return fmt.Errorf("ingest: FilterLogs [%d,%d]: %w", fromBlock, toBlock, err)
		}

		// Sort by (BlockNumber, LogIndex) for deterministic ordering.
		sort.Slice(logs, func(i, j int) bool {
			if logs[i].BlockNumber != logs[j].BlockNumber {
				return logs[i].BlockNumber < logs[j].BlockNumber
			}
			return logs[i].Index < logs[j].Index
		})

		if err := idx.processLogs(ctx, logs); err != nil {
			return err
		}

		// Advance cursor to the end of this batch, recording the hash of the
		// end block rather than the last log's block (which may be earlier).
		endHeader := header
		if toBlock != latestBlock {
			endHeader, err = idx.client.HeaderByNumber(ctx, big.NewInt(toBlock))
			if err != nil {
				return fmt.Errorf("ingest: HeaderByNumber %d: %w", toBlock, err)
			}
		}
		if err := idx.store.AdvanceCursor(ctx, idx.cfg.ContractID, idx.cfg.IndexerName, toBlock, endHeader.Hash().Hex()); err != nil {
			return fmt.Errorf("ingest: AdvanceCursor: %w", err)
		}
		idx.observeCursor(toBlock, endHeader.Hash().Hex())

		fromBlock = toBlock + 1
	}
	return nil
}

func (idx *Indexer) processLogs(ctx context.Context, logs []ethtypes.Log) error {
	for i := range logs {
		log := logs[i]
		lg := slog.With(
			"tx", log.TxHash.Hex(),
			"log_index", log.Index,
			"block", log.BlockNumber,
		)

		// Step 1: Decode.
		event, err := idx.plugin.DecodeEvent(ctx, log)
		if err != nil {
			if errors.Is(err, blockchain.ErrUnknownEvent) {
				lg.Debug("ingest: skipping unknown event topic")
				continue
			}
			// Poisoned event — log and skip.
			lg.Error("ingest: decode failed (poisoned event, skipping)", "err", err)
			continue
		}
		event.ContractID = idx.cfg.ContractID
		event.FlavourID = idx.cfg.FlavourID

		// Step 2: Project decoded event into entity mutations.
		mutations, err := idx.plugin.Project(ctx, event)
		if err != nil {
			return fmt.Errorf("ingest: process log tx_hash=%s log_index=%d: Project: %w",
				log.TxHash.Hex(), log.Index, err)
		}

		// Steps 3–4 run atomically inside storage.SaveEvent.
		if _, err := idx.store.SaveEvent(ctx, event, mutations); err != nil {
			if errors.Is(err, blockchain.ErrEventAlreadyIngested) {
				lg.Debug("ingest: event already ingested, skipping")
				continue
			}
			return fmt.Errorf("ingest: process log tx_hash=%s log_index=%d: SaveEvent: %w",
				log.TxHash.Hex(), log.Index, err)
		}
	}
	return nil
}
