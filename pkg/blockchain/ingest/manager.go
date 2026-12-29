// SPDX-License-Identifier: MIT

package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"github.com/panjf2000/ants/v2"
)

// ManagerConfig configures a Manager. Zero values are replaced by defaults.
type ManagerConfig struct {
	// PollInterval is the target delay between the end of one run and the
	// start of the next. Defaults to 15s.
	PollInterval time.Duration
	// MaxConcurrency caps how many indexers may run at the same time; it is
	// the size of the ants pool. Defaults to runtime.NumCPU().
	MaxConcurrency int
	// BackoffBase is the retry delay after the first failed run. The delay
	// doubles with every further consecutive failure. Defaults to 5s.
	BackoffBase time.Duration
	// BackoffMax caps the retry delay. Defaults to 5m.
	BackoffMax time.Duration
	// RunTimeout bounds a single RunOnce call. Zero means no timeout.
	RunTimeout time.Duration
	// Logger receives manager logs. Nil selects slog.Default().
	Logger *slog.Logger
}

// Sentinel errors returned by Manager.
var (
	// ErrIndexerExists is returned when adding an indexer whose key is already managed.
	ErrIndexerExists = errors.New("ingest: indexer already managed")
	// ErrIndexerNotFound is returned when looking up or removing an unknown indexer key.
	ErrIndexerNotFound = errors.New("ingest: indexer not managed")
	// ErrManagerRunning is returned when Start is called on a running manager.
	ErrManagerRunning = errors.New("ingest: manager already running")
	// ErrNilIndexer is returned when Add receives a nil indexer.
	ErrNilIndexer = errors.New("ingest: nil indexer")
)

// managerEntry is the manager's bookkeeping for one registered indexer.
type managerEntry struct {
	idx *Indexer
	// nextRun is the earliest time the scheduler may start another run.
	nextRun time.Time
	// inFlight is true while a run of this indexer is queued or executing,
	// which prevents overlapping runs of the same indexer.
	inFlight bool
}

// Manager owns a set of Indexers and drives them from a bounded goroutine
// pool (ants). It is the process-wide owner of the indexing loops: callers
// register indexers with Add, call Start once, and call Stop on shutdown.
//
// Scheduling model: one scheduler goroutine wakes on the nearest due time
// (or when an indexer is added) and submits each due indexer to the pool.
// Runs of a single indexer never overlap; MaxConcurrency bounds the total
// number of runs executing at the same time. Failed runs are retried with
// exponential backoff, successful runs on the PollInterval cadence.
//
// A Manager is safe for concurrent use. The scheduler goroutine is owned by
// the manager; indexer runs are owned by the ants pool and are bounded by it.
type Manager struct {
	cfg ManagerConfig
	log *slog.Logger

	mu       sync.Mutex
	indexers map[string]*managerEntry
	running  bool
	pool     *ants.Pool
	cancel   context.CancelFunc
	wake     chan struct{}
	done     chan struct{}
}

// NewManager returns a Manager ready to have indexers added with Add. The
// goroutine pool is created by Start.
func NewManager(cfg ManagerConfig) *Manager {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 15 * time.Second
	}
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = runtime.NumCPU()
	}
	if cfg.BackoffBase <= 0 {
		cfg.BackoffBase = 5 * time.Second
	}
	if cfg.BackoffMax <= 0 {
		cfg.BackoffMax = 5 * time.Minute
	}
	if cfg.BackoffMax < cfg.BackoffBase {
		cfg.BackoffMax = cfg.BackoffBase
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Manager{
		cfg:      cfg,
		log:      cfg.Logger,
		indexers: make(map[string]*managerEntry),
	}
}

// Add registers idx with the manager. If the manager is already running, the
// indexer's first run is scheduled immediately. It returns ErrIndexerExists
// when an indexer with the same key is already managed.
func (m *Manager) Add(idx *Indexer) error {
	if idx == nil {
		return ErrNilIndexer
	}
	key := idx.Key()
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.indexers[key]; exists {
		return fmt.Errorf("%w: %s", ErrIndexerExists, key)
	}
	m.indexers[key] = &managerEntry{idx: idx}
	if m.running {
		m.signalLocked()
	}
	return nil
}

// Remove unregisters the indexer with the given key. An in-flight run is
// allowed to finish, but no further runs are scheduled. It returns
// ErrIndexerNotFound when the key is unknown.
func (m *Manager) Remove(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.indexers[key]; !ok {
		return fmt.Errorf("%w: %s", ErrIndexerNotFound, key)
	}
	delete(m.indexers, key)
	return nil
}

// Lookup returns the registered indexer with the given key, or
// ErrIndexerNotFound.
func (m *Manager) Lookup(key string) (*Indexer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.indexers[key]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrIndexerNotFound, key)
	}
	return e.idx, nil
}

// Start begins polling every registered indexer. It returns
// ErrManagerRunning if the manager is already running, or an error if the
// goroutine pool cannot be created. The supplied context bounds the lifetime
// of every indexer run: cancelling it stops the scheduler and aborts
// in-flight runs.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return ErrManagerRunning
	}
	pool, err := ants.NewPool(m.cfg.MaxConcurrency,
		ants.WithNonblocking(true),
		ants.WithPanicHandler(func(v any) {
			m.log.Error("ingest: indexer panicked", "panic", v)
		}),
	)
	if err != nil {
		m.mu.Unlock()
		return fmt.Errorf("ingest: create worker pool: %w", err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	wake := make(chan struct{}, 1)
	done := make(chan struct{})
	m.pool = pool
	m.cancel = cancel
	m.wake = wake
	m.done = done
	m.running = true
	m.mu.Unlock()

	go m.schedule(runCtx, wake, done)
	return nil
}

// Stop stops scheduling new runs, cancels in-flight runs and waits for the
// scheduler and the pool workers to exit. It is safe to call more than once
// and on a manager that was never started; in both cases it returns nil.
func (m *Manager) Stop(ctx context.Context) error {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return nil
	}
	pool, cancel, done := m.pool, m.cancel, m.done
	m.running = false
	m.pool = nil
	m.cancel = nil
	m.wake = nil
	m.done = nil
	m.mu.Unlock()

	cancel()
	select {
	case <-done:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := pool.ReleaseContext(ctx); err != nil {
		return fmt.Errorf("ingest: release worker pool: %w", err)
	}
	return nil
}

// Running reports whether Start has been called and Stop has not completed.
func (m *Manager) Running() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

// Statuses returns a snapshot of every managed indexer, sorted by key.
func (m *Manager) Statuses() []Status {
	m.mu.Lock()
	out := make([]Status, 0, len(m.indexers))
	for _, e := range m.indexers {
		out = append(out, e.idx.Status())
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Status returns the status of one managed indexer.
func (m *Manager) Status(key string) (Status, error) {
	m.mu.Lock()
	e, ok := m.indexers[key]
	m.mu.Unlock()
	if !ok {
		return Status{}, fmt.Errorf("%w: %s", ErrIndexerNotFound, key)
	}
	return e.idx.Status(), nil
}

// schedule is the manager's control loop. It dispatches due indexers, then
// sleeps until the earliest nextRun, an Add signal, or shutdown.
func (m *Manager) schedule(ctx context.Context, wake <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	for {
		m.dispatch(ctx)
		delay := m.nextDelay()
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}
}

// dispatch submits every due, idle indexer to the pool.
func (m *Manager) dispatch(ctx context.Context) {
	now := time.Now()
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return
	}
	pool := m.pool
	var due []*managerEntry
	for _, e := range m.indexers {
		if e.inFlight || now.Before(e.nextRun) {
			continue
		}
		e.inFlight = true
		due = append(due, e)
	}
	m.mu.Unlock()

	for _, e := range due {
		entry := e // capture per iteration for the closure
		err := pool.Submit(func() { m.run(ctx, entry) })
		if err == nil {
			continue
		}
		// The pool is saturated or closing. Put the indexer back and retry
		// shortly instead of blocking the scheduler.
		m.mu.Lock()
		if cur, ok := m.indexers[entry.idx.Key()]; ok && cur == entry {
			entry.inFlight = false
			entry.nextRun = now.Add(m.retryDelay())
		}
		m.mu.Unlock()
		if errors.Is(err, ants.ErrPoolClosed) {
			return
		}
		m.log.Debug("ingest: worker pool saturated, deferring indexer",
			"key", entry.idx.Key(), "retry_in", m.retryDelay())
	}
}

// run executes one RunOnce inside a pool worker and records the outcome.
func (m *Manager) run(ctx context.Context, e *managerEntry) {
	runCtx := ctx
	cancel := context.CancelFunc(func() {})
	if m.cfg.RunTimeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, m.cfg.RunTimeout)
	}
	defer cancel()

	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("ingest: indexer %s panicked: %v", e.idx.Key(), r)
				// RunOnce did not get the chance to record the outcome.
				e.idx.endRun(err)
				m.log.Error("ingest: indexer panicked", "key", e.idx.Key(),
					"panic", r, "stack", string(debug.Stack()))
			}
		}()
		err = e.idx.RunOnce(runCtx)
	}()
	m.finish(e, err, time.Now())
}

// finish clears the in-flight flag and schedules the next run.
func (m *Manager) finish(e *managerEntry, err error, now time.Time) {
	delay := m.pollDelay(e.idx, err)
	m.mu.Lock()
	// The entry may have been removed and re-added while the run executed;
	// only the entry that was dispatched may be rescheduled.
	if cur, ok := m.indexers[e.idx.Key()]; !ok || cur != e {
		m.mu.Unlock()
		return
	}
	e.inFlight = false
	e.nextRun = now.Add(delay)
	running := m.running
	m.mu.Unlock()
	if running {
		m.signal()
	}
}

// pollDelay returns how long to wait before the next run of idx.
func (m *Manager) pollDelay(idx *Indexer, err error) time.Duration {
	if err == nil || errors.Is(err, context.Canceled) {
		return m.cfg.PollInterval
	}
	return m.backoffFor(idx.Status().ConsecutiveFails)
}

// backoffFor returns the exponential backoff delay for a run that failed
// fails times in a row.
func (m *Manager) backoffFor(fails int) time.Duration {
	if fails < 1 {
		fails = 1
	}
	delay := m.cfg.BackoffBase
	for i := 1; i < fails && delay < m.cfg.BackoffMax; i++ {
		delay *= 2
	}
	if delay > m.cfg.BackoffMax {
		delay = m.cfg.BackoffMax
	}
	return delay
}

// retryDelay is the short wait used when the worker pool is saturated.
func (m *Manager) retryDelay() time.Duration {
	d := m.cfg.PollInterval / 8
	if d > 100*time.Millisecond {
		d = 100 * time.Millisecond
	}
	if d <= 0 {
		d = 10 * time.Millisecond
	}
	return d
}

// nextDelay returns how long the scheduler should sleep before the next
// dispatch.
func (m *Manager) nextDelay() time.Duration {
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running {
		return time.Hour
	}
	min := time.Duration(0)
	first := true
	for _, e := range m.indexers {
		if e.inFlight {
			continue
		}
		d := e.nextRun.Sub(now)
		if d < 0 {
			d = 0
		}
		if first || d < min {
			min, first = d, false
		}
	}
	if first {
		return m.cfg.PollInterval
	}
	return min
}

// signal wakes the scheduler without blocking.
func (m *Manager) signal() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.signalLocked()
}

func (m *Manager) signalLocked() {
	if m.wake == nil {
		return
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}
