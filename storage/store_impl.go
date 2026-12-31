// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pat3icki/glint/storage/internal/queries"
)

// sharedStore holds state shared by the root store and transaction-scoped copies.
// Keeping the mutex here avoids copying a mutex in a shallow struct copy.
type sharedStore struct {
	pool  *pgxpool.Pool
	cache *MemoryStore
	log   *slog.Logger
	dsn   string

	// mu guards lifecycle state, in-flight operations, cache invalidations and
	// cache generations. It is never held across SQL calls or transaction
	// callbacks.
	mu        sync.Mutex
	closeCond *sync.Cond
	closeDone chan struct{}
	closed    bool
	inflight  int
	cacheGen  uint64
}

func (s *Store) initServices() {
	s.Flavour = &flavourService{client: s}
	s.Ingest = &ingestService{client: s}
	s.Event = &eventService{client: s}
	s.Entity = &entityService{client: s}
	s.Queries = s.q
}

// New opens a PostgreSQL pool, verifies connectivity, and returns the storage
// client. It does not apply migrations; call Migrate after New when the process
// owns schema management.
func New(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.DSN == "" {
		return nil, errors.New("storage: DSN is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}

	poolCfg, err := pgxpool.ParseConfig(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("storage: parse dsn: %w", err)
	}
	if cfg.MaxConns > 0 {
		poolCfg.MaxConns = cfg.MaxConns
	}
	if cfg.MinConns > 0 {
		poolCfg.MinConns = cfg.MinConns
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("storage: open postgres: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("storage: ping: %w", err)
	}

	sh := &sharedStore{
		pool:  pool,
		cache: cfg.Cache,
		log:   cfg.Logger,
		dsn:   cfg.DSN,
	}
	sh.closeCond = sync.NewCond(&sh.mu)
	sh.closeDone = make(chan struct{})
	s := &Store{
		shared: sh,
		q:      queries.New(pool),
	}
	s.initServices()
	return s, nil
}

// Migrate applies pending embedded PostgreSQL migrations using golang-migrate.
// When ignoreCurrent is true, an already-current database is not treated as an error.
func (s *Store) Migrate(ctx context.Context, ignoreCurrent bool) error {
	if err := s.acquire(); err != nil {
		return err
	}
	defer s.release()
	if s.tx != nil {
		return errors.New("storage: cannot migrate from a transaction-scoped store")
	}
	if err := applyMigrations(ctx, s.shared.dsn, ignoreCurrent); err != nil {
		if !ignoreCurrent && errors.Is(err, migrate.ErrNoChange) {
			return err
		}
		return fmt.Errorf("storage: apply migrations: %w", err)
	}
	return nil
}

// Ping verifies the database connection is still alive.
func (s *Store) Ping(ctx context.Context) error {
	if err := s.acquire(); err != nil {
		return err
	}
	defer s.release()
	if err := s.shared.pool.Ping(ctx); err != nil {
		return fmt.Errorf("storage: ping: %w", err)
	}
	return nil
}

// Close is idempotent and safe for concurrent callers. It waits for in-flight
// operations on the root store to finish before closing the pool; do not call
// Close from inside a Store operation or WithTx callback.
func (s *Store) Close() error {
	if s.tx != nil {
		return errors.New("storage: cannot close a transaction-scoped store")
	}
	sh := s.shared
	sh.mu.Lock()
	if sh.closeDone == nil {
		sh.closeDone = make(chan struct{})
	}
	done := sh.closeDone
	alreadyClosed := sh.closed
	if !alreadyClosed {
		sh.closed = true
		for sh.inflight > 0 {
			if sh.closeCond == nil {
				sh.closeCond = sync.NewCond(&sh.mu)
			}
			sh.closeCond.Wait()
		}
	}
	sh.mu.Unlock()
	if alreadyClosed {
		<-done
		return nil
	}
	sh.pool.Close()
	close(done)
	return nil
}

// acquire blocks new root-store operations once Close has started, while
// allowing in-flight operations to complete. Transaction-scoped stores are
// already covered by the parent WithTx in-flight guard, so they bypass it.
func (s *Store) acquire() error {
	if s.tx != nil {
		return nil
	}
	sh := s.shared
	sh.mu.Lock()
	if sh.closed {
		sh.mu.Unlock()
		return errors.New("storage: store is closed")
	}
	sh.inflight++
	sh.mu.Unlock()
	return nil
}

func (s *Store) release() {
	if s.tx != nil {
		return
	}
	sh := s.shared
	sh.mu.Lock()
	sh.inflight--
	if sh.inflight == 0 && sh.closeCond != nil {
		sh.closeCond.Broadcast()
	}
	sh.mu.Unlock()
}

// WithTx runs fn inside a transaction. Nested calls reuse the active
// transaction. Cache invalidations queued by fn run only after commit.
func (s *Store) WithTx(ctx context.Context, fn func(tx *Store) error) error {
	if err := s.acquire(); err != nil {
		return err
	}
	defer s.release()
	return s.withTxLocked(ctx, fn)
}

func (s *Store) withTxLocked(ctx context.Context, fn func(tx *Store) error) error {
	if fn == nil {
		return errors.New("storage: WithTx callback is nil")
	}
	if s.tx != nil {
		return fn(s)
	}

	tx, err := s.shared.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("storage: begin tx: %w", err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		// Rollback even when fn panics or ctx was canceled, so the connection
		// is returned to the pool and Close cannot hang on it.
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()

	txStore := &Store{
		shared: s.shared,
		q:      queries.New(tx),
		tx:     tx,
	}
	txStore.initServices()
	if err := fn(txStore); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("storage: commit: %w", err)
	}
	committed = true
	txStore.runPendingCacheOps()
	return nil
}

func (s *Store) runPendingCacheOps() {
	if s.shared.cache == nil {
		return
	}
	s.pendingMu.Lock()
	ops := s.pending
	s.pending = nil
	s.pendingMu.Unlock()
	if len(ops) == 0 {
		return
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	if s.shared.closed {
		return
	}
	s.shared.cacheGen++
	for _, op := range ops {
		op(s.shared.cache)
	}
}

func (s *Store) queueInvalidateABISchemas(flavour, typ string) {
	if s.shared.cache == nil {
		return
	}
	op := func(cache *MemoryStore) {
		cache.InvalidateABISchemas(flavour, typ)
	}
	if s.tx != nil {
		s.pendingMu.Lock()
		s.pending = append(s.pending, op)
		s.pendingMu.Unlock()
		return
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	if s.shared.closed {
		return
	}
	s.shared.cacheGen++
	op(s.shared.cache)
}

// cacheGeneration captures the current cache generation before a read-through
// query. A cache fill is only applied if the generation is unchanged, so a
// query racing with an invalidation cannot resurrect stale data.
func (s *Store) cacheGeneration() uint64 {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	return s.shared.cacheGen
}

func (s *Store) putCachedABISchemaIfCurrent(gen uint64, row ABISchema) {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	if s.shared.closed || s.shared.cache == nil || s.shared.cacheGen != gen {
		return
	}
	s.shared.cache.PutABISchemas([]ABISchema{row})
}

func (s *Store) replaceCachedABISchemasIfCurrent(gen uint64, flavour, typ string, rows []ABISchema) {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	if s.shared.closed || s.shared.cache == nil || s.shared.cacheGen != gen {
		return
	}
	s.shared.cache.ReplaceABISchemas(flavour, typ, rows)
}
