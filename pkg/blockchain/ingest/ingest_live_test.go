// SPDX-License-Identifier: MIT

package ingest

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/pat3icki/glint/tests"
)

// Live indexer tests run for every flavour in tests.AllFlavours().
func TestLiveIngest(t *testing.T) {
	tests.ForEachFlavour(t, func(t *testing.T, f *tests.LiveFixture) {
		ctx := context.Background()
		const indexerName = "live-test-indexer"

		idx := New(Config{IndexerName: indexerName}, f.Plugin, f.Eth, f.Store.Ingest)
		if err := idx.RunOnce(ctx); err != nil {
			t.Fatalf("RunOnce: %v", err)
		}

		block, hash, err := f.Store.Ingest.GetCursor(ctx, f.Plugin.ContractID(), indexerName)
		if err != nil {
			t.Fatalf("GetCursor: %v", err)
		}
		if block == 0 || hash == "" {
			t.Errorf("cursor = (%d, %q), want advanced cursor", block, hash)
		}
		st := idx.Status()
		if st.State != StateIdle || st.Runs != 1 || st.ConsecutiveFails != 0 {
			t.Errorf("status = %+v, want idle after one successful run", st)
		}
		if st.LastBlock != block || st.LastBlockHash != hash {
			t.Errorf("status cursor = (%d, %q), want (%d, %q)", st.LastBlock, st.LastBlockHash, block, hash)
		}

		conn, err := pgx.Connect(ctx, tests.PostgresDSN())
		if err != nil {
			t.Fatalf("connect postgres: %v", err)
		}
		defer conn.Close(ctx)

		var events, entities int
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM blockchain.contract_events WHERE contract_id = $1`, f.Plugin.ContractID()).Scan(&events); err != nil {
			t.Fatalf("count events: %v", err)
		}
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM blockchain.contract_entities WHERE contract_id = $1`, f.Plugin.ContractID()).Scan(&entities); err != nil {
			t.Fatalf("count entities: %v", err)
		}
		if events == 0 {
			t.Error("no events ingested from Anvil logs")
		}
		if entities == 0 {
			t.Error("no entities projected from Anvil logs")
		}

		// Re-running is idempotent: no duplicate events are stored.
		if err := idx.RunOnce(ctx); err != nil {
			t.Fatalf("second RunOnce: %v", err)
		}
		var eventsAgain int
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM blockchain.contract_events WHERE contract_id = $1`, f.Plugin.ContractID()).Scan(&eventsAgain); err != nil {
			t.Fatalf("count events after re-run: %v", err)
		}
		if eventsAgain != events {
			t.Errorf("events after re-run = %d, want %d", eventsAgain, events)
		}
	})
}
