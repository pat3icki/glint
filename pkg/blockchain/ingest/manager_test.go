// SPDX-License-Identifier: MIT

package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	gethtypes "github.com/ethereum/go-ethereum/core/types"

	"github.com/pat3icki/glint/pkg/blockchain"
)

// failingStore forces a GetCursor error so RunOnce fails deterministically.
type failingStore struct{ *fakeStore }

func (s *failingStore) GetCursor(context.Context, uuid.UUID, string) (int64, string, error) {
	return 0, "", errors.New("db down")
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not met within %s", timeout)
}

func stopManager(t *testing.T, m *Manager) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := m.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestManagerLifecycle(t *testing.T) {
	idx := newIndexer(Config{IndexerName: "main"}, fakePlugin{}, nil, &fakeStore{})
	m := NewManager(ManagerConfig{})

	if err := m.Add(idx); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := m.Add(idx); !errors.Is(err, ErrIndexerExists) {
		t.Fatalf("duplicate Add error = %v, want ErrIndexerExists", err)
	}
	if err := m.Add(nil); !errors.Is(err, ErrNilIndexer) {
		t.Fatalf("Add(nil) error = %v, want ErrNilIndexer", err)
	}

	got, err := m.Lookup(idx.Key())
	if err != nil || got != idx {
		t.Fatalf("Lookup = %v, %v, want the registered indexer", got, err)
	}
	if _, err := m.Lookup("missing"); !errors.Is(err, ErrIndexerNotFound) {
		t.Fatalf("Lookup(missing) error = %v, want ErrIndexerNotFound", err)
	}
	if s, err := m.Status(idx.Key()); err != nil || s.Key != idx.Key() {
		t.Fatalf("Status = %+v, %v", s, err)
	}
	if _, err := m.Status("missing"); !errors.Is(err, ErrIndexerNotFound) {
		t.Fatalf("Status(missing) error = %v, want ErrIndexerNotFound", err)
	}
	if len(m.Statuses()) != 1 {
		t.Fatalf("Statuses() len = %d, want 1", len(m.Statuses()))
	}

	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !m.Running() {
		t.Fatal("Running() = false after Start")
	}
	if err := m.Start(context.Background()); !errors.Is(err, ErrManagerRunning) {
		t.Fatalf("second Start error = %v, want ErrManagerRunning", err)
	}

	stopManager(t, m)
	if m.Running() {
		t.Fatal("Running() = true after Stop")
	}
	if err := m.Stop(context.Background()); err != nil {
		t.Fatalf("second Stop: %v", err)
	}

	if err := m.Remove(idx.Key()); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if err := m.Remove(idx.Key()); !errors.Is(err, ErrIndexerNotFound) {
		t.Fatalf("second Remove error = %v, want ErrIndexerNotFound", err)
	}
	if len(m.Statuses()) != 0 {
		t.Fatalf("Statuses() len = %d after Remove, want 0", len(m.Statuses()))
	}
}

func TestManagerRunsIndexers(t *testing.T) {
	header := testHeader(10)
	store := &fakeStore{}
	client := &fakeRPCClient{latest: header, headers: map[int64]*gethtypes.Header{}}
	idx := newIndexer(Config{
		IndexerName: "main",
		StartBlock:  blockPtr(0),
	}, fakePlugin{}, client, store)

	m := NewManager(ManagerConfig{PollInterval: 20 * time.Millisecond, MaxConcurrency: 2})
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer stopManager(t, m)

	// Adding after Start must schedule the first run without waiting for a tick.
	if err := m.Add(idx); err != nil {
		t.Fatalf("Add: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		s, err := m.Status(idx.Key())
		return err == nil && s.Runs >= 1 && s.State == StateIdle
	})

	s, err := m.Status(idx.Key())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if s.LastBlock != 10 || s.LastBlockHash != header.Hash().Hex() {
		t.Fatalf("status = %+v, want cursor at block 10 with its hash", s)
	}
	if s.LastError != "" || s.ConsecutiveFails != 0 {
		t.Fatalf("status = %+v, want a clean run", s)
	}
}

func TestManagerBackoff(t *testing.T) {
	idx := newIndexer(Config{
		IndexerName: "failing",
		StartBlock:  blockPtr(0),
	}, fakePlugin{}, nil, &failingStore{&fakeStore{}})

	m := NewManager(ManagerConfig{
		PollInterval:   10 * time.Millisecond,
		MaxConcurrency: 1,
		BackoffBase:    30 * time.Millisecond,
		BackoffMax:     200 * time.Millisecond,
	})
	if err := m.Add(idx); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer stopManager(t, m)

	waitFor(t, 3*time.Second, func() bool {
		s, err := m.Status(idx.Key())
		return err == nil && s.ConsecutiveFails >= 2 && s.State == StateBackoff
	})
	s, _ := m.Status(idx.Key())
	if s.LastError == "" {
		t.Fatal("LastError is empty after failed runs")
	}

	// The delay grows with the number of consecutive failures and is capped.
	if got := m.backoffFor(1); got != 30*time.Millisecond {
		t.Fatalf("backoffFor(1) = %s, want 30ms", got)
	}
	if got := m.backoffFor(2); got != 60*time.Millisecond {
		t.Fatalf("backoffFor(2) = %s, want 60ms", got)
	}
	if got := m.backoffFor(10); got != 200*time.Millisecond {
		t.Fatalf("backoffFor(10) = %s, want the 200ms cap", got)
	}
}

func TestManagerBoundsConcurrency(t *testing.T) {
	var mu sync.Mutex
	var running, maxRunning int
	plugin := fakePlugin{
		decode: func(gethtypes.Log) (*blockchain.DecodedEvent, error) {
			mu.Lock()
			running++
			if running > maxRunning {
				maxRunning = running
			}
			mu.Unlock()
			time.Sleep(30 * time.Millisecond)
			mu.Lock()
			running--
			mu.Unlock()
			return &blockchain.DecodedEvent{Data: json.RawMessage(`{"i":1}`)}, nil
		},
	}
	client := &fakeRPCClient{
		latest:  testHeader(10),
		headers: map[int64]*gethtypes.Header{},
		logs:    []gethtypes.Log{testBlockLog(10, 0)},
	}

	m := NewManager(ManagerConfig{PollInterval: 15 * time.Millisecond, MaxConcurrency: 1})
	var keys []string
	for _, name := range []string{"a", "b"} {
		idx := newIndexer(Config{IndexerName: name, StartBlock: blockPtr(0)},
			fakePlugin{decode: plugin.decode, address: common.HexToAddress("0x" + name)},
			client, &fakeStore{})
		if err := m.Add(idx); err != nil {
			t.Fatalf("Add: %v", err)
		}
		keys = append(keys, idx.Key())
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer stopManager(t, m)

	waitFor(t, 3*time.Second, func() bool {
		for _, key := range keys {
			s, err := m.Status(key)
			if err != nil || s.Runs < 1 {
				return false
			}
		}
		return true
	})

	mu.Lock()
	got := maxRunning
	mu.Unlock()
	if got != 1 {
		t.Fatalf("max concurrent runs = %d, want 1 (MaxConcurrency)", got)
	}
}

func TestManagerStopCancelsInFlightRun(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	plugin := fakePlugin{
		decode: func(gethtypes.Log) (*blockchain.DecodedEvent, error) {
			once.Do(func() { close(started) })
			<-release
			return &blockchain.DecodedEvent{Data: json.RawMessage(`{"i":1}`)}, nil
		},
	}
	client := &fakeRPCClient{
		latest:  testHeader(10),
		headers: map[int64]*gethtypes.Header{},
		logs:    []gethtypes.Log{testBlockLog(10, 0)},
	}
	idx := newIndexer(Config{IndexerName: "blocked", StartBlock: blockPtr(0)},
		plugin, client, &fakeStore{})

	m := NewManager(ManagerConfig{PollInterval: time.Hour, MaxConcurrency: 1})
	if err := m.Add(idx); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if err := m.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	<-started // a run is executing and blocked in the plugin

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := m.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop error = %v, want context.DeadlineExceeded while a run is blocked", err)
	}
	if m.Running() {
		t.Fatal("Running() = true after Stop")
	}
	close(release) // let the blocked worker exit
}
