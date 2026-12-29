// SPDX-License-Identifier: MIT

package ingest

import (
	"time"

	"github.com/google/uuid"
)

// State describes the lifecycle state of an Indexer process.
type State string

const (
	// StateIdle means the indexer is registered but no run is executing.
	// The manager schedules the next poll.
	StateIdle State = "idle"

	// StateRunning means RunOnce is executing right now.
	StateRunning State = "running"

	// StateBackoff means the last run failed and the indexer is waiting
	// before retrying.
	StateBackoff State = "backoff"

	// StateStopped means the indexer was halted by a cancelled context,
	// usually because its manager is shutting down.
	StateStopped State = "stopped"
)

// Status is a point-in-time snapshot of an Indexer's process state. It is a
// plain value and is safe to copy, compare and serialise.
type Status struct {
	// Key uniquely identifies the indexer: "<network>:<address>".
	Key string `json:"key"`
	// ContractID is the UUID of the contract being indexed.
	ContractID uuid.UUID `json:"contract_id"`
	// IndexerName is the cursor key of this indexer instance.
	IndexerName string `json:"indexer_name"`
	// State is the current lifecycle state.
	State State `json:"state"`

	// LastBlock is the most recent block whose cursor has been advanced. It
	// reflects the stored cursor until the first run moves it.
	LastBlock int64 `json:"last_block"`
	// LastBlockHash is the hash of LastBlock, empty when unknown.
	LastBlockHash string `json:"last_block_hash"`

	// LastRunAt is when the current or most recent run started.
	LastRunAt time.Time `json:"last_run_at"`
	// LastSuccessAt is when the most recent run completed without error.
	LastSuccessAt time.Time `json:"last_success_at"`
	// LastError is the most recent run error, cleared by the next success.
	LastError string `json:"last_error,omitempty"`
	// ConsecutiveFails counts back-to-back failed runs; a success resets it.
	ConsecutiveFails int `json:"consecutive_fails"`

	// Runs counts every RunOnce invocation, successful or not.
	Runs int64 `json:"runs"`
}
