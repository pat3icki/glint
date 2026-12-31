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
	"strings"
	"sync"
	"time"

	ethereum "github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/google/uuid"

	"github.com/pat3icki/glint/pkg/blockchain"
)

// Store is the persistence boundary used by Indexer. storage.IngestService implements it.
type Store interface {
	// GetCursor returns the last ingested block number and hash for a contract+indexer pair.
	// Returns blockchain.ErrCursorNotFound when no cursor row exists yet.
	GetCursor(ctx context.Context, contractID uuid.UUID, indexerName string) (int64, string, error)
	// AdvanceCursor upserts the ingestion cursor for a contract+indexer pair.
	AdvanceCursor(ctx context.Context, contractID uuid.UUID, indexerName string, blockNumber int64, blockHash string) error
	// GetLatestBlock returns the last block already covered for the contract,
	// or blockchain.ErrBlockNotFound when no block has been ingested yet.
	GetLatestBlock(ctx context.Context, contractID uuid.UUID) (int64, error)
	// GetFlavour returns the flavour details for the contract.
	GetFlavour(ctx context.Context, contractID uuid.UUID) (*blockchain.FlavourDetails, error)
	// SaveEvent inserts an event and applies its entity mutations atomically.
	// It returns blockchain.ErrEventAlreadyIngested when the event was already ingested.
	SaveEvent(ctx context.Context, event *blockchain.DecodedEvent, mutations []blockchain.EntityMutation) (int64, error)
}

type rpcClient interface {
	HeaderByNumber(ctx context.Context, number *big.Int) (*ethtypes.Header, error)
	FilterLogs(ctx context.Context, q ethereum.FilterQuery) ([]ethtypes.Log, error)
}

// Config holds per-run configuration for the indexer.
type Config struct {
	// IndexerName identifies this indexer instance (used as cursor key).
	IndexerName string
	// StartBlock is the block to start from if no cursor exists. When nil,
	// indexing resumes after Store.GetLatestBlock.
	StartBlock *int64
	// BlockBatchSize is the number of blocks fetched per FilterLogs call.
	// Defaults to 2000 if zero.
	BlockBatchSize int64
}

// Indexer runs the ingest pipeline for a single contract, identified by its
// plugin's ID, Network and Address as they are when New is called.
type Indexer struct {
	cfg    Config
	plugin blockchain.Plugin
	client rpcClient
	store  Store

	key        string
	contractID uuid.UUID
	address    common.Address
	// flavourID is resolved by the first run; only runs access it.
	flavourID string

	// mu guards status. RunOnce is the only writer; Status and the manager
	// may read concurrently.
	mu     sync.Mutex
	status Status
}

// New creates a new Indexer backed by the given Ethereum client.
func New(cfg Config, p blockchain.Plugin, c bind.ContractBackend, s Store) *Indexer {
	return newIndexer(cfg, p, c, s)
}

func newIndexer(cfg Config, p blockchain.Plugin, c rpcClient, s Store) *Indexer {
	if cfg.BlockBatchSize == 0 {
		cfg.BlockBatchSize = 2000
	}
	cfg.StartBlock = cloneBlock(cfg.StartBlock)
	contractID, address := p.ContractID(), p.Address()
	key := indexerKey(p.Network(), address)
	return &Indexer{
		cfg:        cfg,
		plugin:     p,
		client:     c,
		store:      s,
		key:        key,
		contractID: contractID,
		address:    address,
		status: Status{
			Key:         key,
			ContractID:  contractID,
			IndexerName: cfg.IndexerName,
			State:       StateIdle,
		},
	}
}

// indexerKey returns the stable identity of an indexer. The manager uses it
// as map key; it is also reported in Status.Key.
func indexerKey(network string, address common.Address) string {
	return network + ":" + strings.ToLower(address.Hex())
}

func cloneBlock(b *int64) *int64 {
	if b == nil {
		return nil
	}
	v := *b
	return &v
}

// Key returns the indexer identity: "<network>:<address>".
func (idx *Indexer) Key() string { return idx.key }

// Config returns a copy of the indexer's configuration.
func (idx *Indexer) Config() Config {
	cfg := idx.cfg
	cfg.StartBlock = cloneBlock(cfg.StartBlock)
	return cfg
}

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
	if err := idx.resolveFlavour(ctx); err != nil {
		return err
	}
	cursorBlock, cursorHash, err := idx.store.GetCursor(ctx, idx.contractID, idx.cfg.IndexerName)
	switch {
	case err == nil:
		idx.observeCursor(cursorBlock, cursorHash)
	case !errors.Is(err, blockchain.ErrCursorNotFound):
		return fmt.Errorf("ingest: GetCursor: %w", err)
	case idx.cfg.StartBlock != nil:
		cursorBlock = *idx.cfg.StartBlock - 1
	default:
		cursorBlock, err = idx.store.GetLatestBlock(ctx, idx.contractID)
		if err != nil {
			return fmt.Errorf("ingest: GetLatestBlock: %w", err)
		}
	}
	fromBlock := cursorBlock + 1 // resume from the block after the last processed one

	header, err := idx.client.HeaderByNumber(ctx, nil)
	if err != nil {
		return fmt.Errorf("ingest: HeaderByNumber: %w", err)
	}
	latestBlock := header.Number.Int64()
	if fromBlock > latestBlock {
		slog.Debug("ingest: nothing to do", "contract", idx.contractID, "from", fromBlock, "latest", latestBlock)
		return nil
	}

	addr := idx.address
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
		if err := idx.store.AdvanceCursor(ctx, idx.contractID, idx.cfg.IndexerName, toBlock, endHeader.Hash().Hex()); err != nil {
			return fmt.Errorf("ingest: AdvanceCursor: %w", err)
		}
		idx.observeCursor(toBlock, endHeader.Hash().Hex())

		fromBlock = toBlock + 1
	}
	return nil
}

// resolveFlavour looks up the contract's flavour once and checks that it
// matches the plugin.
func (idx *Indexer) resolveFlavour(ctx context.Context) error {
	if idx.contractID == uuid.Nil {
		return blockchain.ErrMissingContractID
	}
	if idx.flavourID != "" {
		return nil
	}
	flavour, err := idx.store.GetFlavour(ctx, idx.contractID)
	if err != nil {
		return fmt.Errorf("ingest: GetFlavour: %w", err)
	}
	if flavour.FlavourName != idx.plugin.FlavourName() {
		return fmt.Errorf("%w: contract %s is %q, plugin is %q", blockchain.ErrFlavourMismatch,
			idx.contractID, flavour.FlavourName, idx.plugin.FlavourName())
	}
	idx.flavourID = flavour.FlavourID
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
		event.ContractID = idx.contractID
		event.FlavourID = idx.flavourID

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
