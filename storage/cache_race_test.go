// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/pat3icki/glint/storage/internal/queries"
)

type blockingGetABIQuerier struct {
	queries.Querier
	started chan struct{}
	release chan struct{}
}

func (q *blockingGetABIQuerier) GetABISchema(context.Context, queries.GetABISchemaParams) (queries.GetABISchemaRow, error) {
	close(q.started)
	<-q.release
	return queries.GetABISchemaRow{
		Data:            json.RawMessage(`{"v":1}`),
		CallKind:        "none",
		StateMutability: "none",
	}, nil
}

type blockingListABIQuerier struct {
	queries.Querier
	started chan struct{}
	release chan struct{}
}

func (q *blockingListABIQuerier) ListABISchemas(context.Context, queries.ListABISchemasParams) ([]queries.BlockchainFlavourAbiSchema, error) {
	close(q.started)
	<-q.release
	return []queries.BlockchainFlavourAbiSchema{{
		Flavour: "flav",
		Type:    "event",
		Name:    "A",
		Data:    json.RawMessage(`{"v":1}`),
	}}, nil
}

func TestReadThroughCacheDoesNotStoreStaleFillAfterInvalidation(t *testing.T) {
	t.Run("GetABISchema", func(t *testing.T) {
		cache := NewMemoryStore()
		q := &blockingGetABIQuerier{started: make(chan struct{}), release: make(chan struct{})}
		s := &Store{
			shared: &sharedStore{cache: cache, log: slog.Default()},
			q:      q,
		}
		s.initServices()
		key := ABISchemaKey{FlavourName: "flav", Type: "event", Name: "A"}

		type result struct {
			data json.RawMessage
			err  error
		}
		done := make(chan result, 1)
		go func() {
			data, err := s.Flavour.GetABISchema(context.Background(), key)
			done <- result{data: data, err: err}
		}()

		<-q.started
		s.queueInvalidateABISchemas(key.FlavourName, key.Type)
		close(q.release)

		res := <-done
		if res.err != nil {
			t.Fatalf("GetABISchema: %v", res.err)
		}
		if string(res.data) != `{"v":1}` {
			t.Fatalf("GetABISchema data = %s, want v=1", res.data)
		}
		if _, ok := cache.GetABISchema(key); ok {
			t.Fatal("stale GetABISchema result was written to cache after invalidation")
		}
	})

	t.Run("ListABISchemas", func(t *testing.T) {
		cache := NewMemoryStore()
		q := &blockingListABIQuerier{started: make(chan struct{}), release: make(chan struct{})}
		s := &Store{
			shared: &sharedStore{cache: cache, log: slog.Default()},
			q:      q,
		}
		s.initServices()

		type result struct {
			rows []ABISchema
			err  error
		}
		done := make(chan result, 1)
		go func() {
			rows, err := s.Flavour.ListABISchemas(context.Background(), "flav", "event")
			done <- result{rows: rows, err: err}
		}()

		<-q.started
		s.queueInvalidateABISchemas("flav", "event")
		close(q.release)

		res := <-done
		if res.err != nil {
			t.Fatalf("ListABISchemas: %v", res.err)
		}
		if len(res.rows) != 1 || string(res.rows[0].Data) != `{"v":1}` {
			t.Fatalf("ListABISchemas rows = %+v", res.rows)
		}
		if _, ok := cache.GetABISchemas("flav", "event"); ok {
			t.Fatal("stale ListABISchemas result was written to cache after invalidation")
		}
	})
}
