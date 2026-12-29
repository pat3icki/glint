// SPDX-License-Identifier: MIT

package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"math/big"
	"strings"
	"testing"

	ethereum "github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	gethtypes "github.com/ethereum/go-ethereum/core/types"

	"github.com/pat3icki/glint/pkg/blockchain"
)

type savedCall struct {
	event     *blockchain.DecodedEvent
	mutations []blockchain.EntityMutation
}

type cursorAdvance struct {
	contractID  uuid.UUID
	indexerName string
	blockNumber int64
	blockHash   string
}

type fakeStore struct {
	saved   []savedCall
	saveErr func(*blockchain.DecodedEvent) error

	hasCursor   bool
	cursorBlock int64
	cursorHash  string
	advances    []cursorAdvance

	latest      *int64 // nil means no block is recorded
	latestCalls int
	flavourKey  string // defaults to "test"
}

func (f *fakeStore) GetLatestBlock(context.Context, uuid.UUID) (int64, error) {
	f.latestCalls++
	if f.latest == nil {
		return 0, blockchain.ErrBlockNotFound
	}
	return *f.latest, nil
}

func (f *fakeStore) GetFlavour(context.Context, uuid.UUID) (*blockchain.FlavourDetails, error) {
	key := f.flavourKey
	if key == "" {
		key = "test"
	}
	return &blockchain.FlavourDetails{ID: "flavour-uuid", FlavourKey: key}, nil
}

func (f *fakeStore) GetCursor(context.Context, uuid.UUID, string) (int64, string, error) {
	if !f.hasCursor {
		return 0, "", blockchain.ErrCursorNotFound
	}
	return f.cursorBlock, f.cursorHash, nil
}

func (f *fakeStore) AdvanceCursor(_ context.Context, contractID uuid.UUID, indexerName string, blockNumber int64, blockHash string) error {
	f.advances = append(f.advances, cursorAdvance{
		contractID:  contractID,
		indexerName: indexerName,
		blockNumber: blockNumber,
		blockHash:   blockHash,
	})
	f.hasCursor = true
	f.cursorBlock = blockNumber
	f.cursorHash = blockHash
	return nil
}

func (f *fakeStore) SaveEvent(_ context.Context, event *blockchain.DecodedEvent, mutations []blockchain.EntityMutation) (int64, error) {
	if f.saveErr != nil {
		if err := f.saveErr(event); err != nil {
			return 0, err
		}
	}
	f.saved = append(f.saved, savedCall{
		event:     event,
		mutations: append([]blockchain.EntityMutation(nil), mutations...),
	})
	return int64(len(f.saved)), nil
}

type fakePlugin struct {
	noID    bool
	address common.Address
	decode  func(gethtypes.Log) (*blockchain.DecodedEvent, error)
	project func(*blockchain.DecodedEvent) ([]blockchain.EntityMutation, error)
}

func (fakePlugin) FlavourName() string           { return "test" }
func (p fakePlugin) FlavourKey() string          { return blockchain.FlavourKey("testnet", p.Address()) }
func (fakePlugin) Network() string               { return "testnet" }
func (fakePlugin) ChainID() uint64               { return 1 }
func (fakePlugin) DisplayName() string           { return "Test" }
func (fakePlugin) Description() string           { return "" }
func (fakePlugin) SchemaVersion() int            { return 1 }
func (fakePlugin) ConfigSchema() json.RawMessage { return json.RawMessage(`{}`) }
func (p fakePlugin) Address() common.Address {
	if p.address == (common.Address{}) {
		return common.HexToAddress("0xabc")
	}
	return p.address
}
func (p fakePlugin) ID() uuid.UUID {
	if p.noID {
		return uuid.Nil
	}
	return uuid.MustParse("11111111-1111-1111-1111-111111111111")
}
func (fakePlugin) SetID(uuid.UUID)                    {}
func (fakePlugin) ABI() abi.ABI                       { return abi.ABI{} }
func (fakePlugin) EventTypes() []blockchain.EventType { return nil }
func (fakePlugin) EntityTypes() []blockchain.EntityType {
	return nil
}
func (p fakePlugin) DecodeEvent(_ context.Context, log gethtypes.Log) (*blockchain.DecodedEvent, error) {
	if p.decode == nil {
		return &blockchain.DecodedEvent{Data: json.RawMessage(fmt.Sprintf(`{"i":%d}`, log.Index))}, nil
	}
	return p.decode(log)
}
func (p fakePlugin) Project(_ context.Context, event *blockchain.DecodedEvent) ([]blockchain.EntityMutation, error) {
	if p.project == nil {
		return []blockchain.EntityMutation{{
			Op:         blockchain.OpUpsert,
			EntityType: "thing",
			EntityKey:  string(event.Data),
			State:      event.Data,
		}}, nil
	}
	return p.project(event)
}
func (fakePlugin) FunctionSchema(string) json.RawMessage      { return nil }
func (fakePlugin) ABISchemas() []blockchain.ABISchema         { return nil }
func (fakePlugin) EncodeCaller(string, any) ([]byte, error)   { return nil, nil }
func (fakePlugin) EncodeTransact(string, any) ([]byte, error) { return nil, nil }

func testLogs(n int) []gethtypes.Log {
	logs := make([]gethtypes.Log, n)
	for i := range logs {
		logs[i] = gethtypes.Log{
			BlockNumber: 10,
			Index:       uint(i),
			TxHash:      common.HexToHash(fmt.Sprintf("0x%064x", i+1)),
		}
	}
	return logs
}

func TestProcessLogsSkipsPoisonedAndDuplicateEvents(t *testing.T) {
	store := &fakeStore{
		saveErr: func(e *blockchain.DecodedEvent) error {
			if string(e.Data) == `{"i":3}` {
				return blockchain.ErrEventAlreadyIngested
			}
			return nil
		},
	}
	plugin := fakePlugin{
		decode: func(log gethtypes.Log) (*blockchain.DecodedEvent, error) {
			switch log.Index {
			case 1:
				return nil, blockchain.ErrUnknownEvent
			case 2:
				return nil, errors.New("malformed data")
			default:
				return &blockchain.DecodedEvent{Data: json.RawMessage(fmt.Sprintf(`{"i":%d}`, log.Index))}, nil
			}
		},
	}
	idx := New(Config{}, plugin, nil, store)
	if err := idx.resolveFlavour(context.Background()); err != nil {
		t.Fatalf("resolveFlavour: %v", err)
	}

	if err := idx.processLogs(context.Background(), testLogs(5)); err != nil {
		t.Fatalf("processLogs: %v", err)
	}
	if len(store.saved) != 2 {
		t.Fatalf("saved %d events, want 2", len(store.saved))
	}
	if string(store.saved[0].event.Data) != `{"i":0}` || string(store.saved[1].event.Data) != `{"i":4}` {
		t.Fatalf("saved data = %s, %s", store.saved[0].event.Data, store.saved[1].event.Data)
	}
	for _, call := range store.saved {
		if call.event.ContractID != uuid.MustParse("11111111-1111-1111-1111-111111111111") || call.event.FlavourID != "flavour-uuid" {
			t.Fatalf("event ids not stamped: %+v", call.event)
		}
		if len(call.mutations) != 1 || call.mutations[0].EntityKey != string(call.event.Data) {
			t.Fatalf("mutations = %+v", call.mutations)
		}
	}
}

func TestProcessLogsProjectError(t *testing.T) {
	store := &fakeStore{}
	plugin := fakePlugin{
		project: func(*blockchain.DecodedEvent) ([]blockchain.EntityMutation, error) {
			return nil, errors.New("projection failed")
		},
	}
	idx := New(Config{}, plugin, nil, store)
	err := idx.processLogs(context.Background(), testLogs(1))
	if err == nil || !strings.Contains(err.Error(), "Project") {
		t.Fatalf("processLogs error = %v, want Project error", err)
	}
	if len(store.saved) != 0 {
		t.Fatalf("saved %d events after Project failure", len(store.saved))
	}
}

func TestProcessLogsSaveEventError(t *testing.T) {
	store := &fakeStore{
		saveErr: func(*blockchain.DecodedEvent) error { return errors.New("db down") },
	}
	idx := New(Config{}, fakePlugin{}, nil, store)
	err := idx.processLogs(context.Background(), testLogs(1))
	if err == nil || !strings.Contains(err.Error(), "SaveEvent") {
		t.Fatalf("processLogs error = %v, want SaveEvent error", err)
	}
}

func TestNewDefaultBatchSize(t *testing.T) {
	idx := New(Config{}, fakePlugin{}, nil, &fakeStore{})
	if idx.cfg.BlockBatchSize != 2000 {
		t.Fatalf("BlockBatchSize = %d, want 2000", idx.cfg.BlockBatchSize)
	}
}

type fakeRPCClient struct {
	latest      *gethtypes.Header
	headers     map[int64]*gethtypes.Header
	logs        []gethtypes.Log
	headerCalls []int64
}

func (f *fakeRPCClient) HeaderByNumber(_ context.Context, number *big.Int) (*gethtypes.Header, error) {
	if number == nil {
		return f.latest, nil
	}
	n := number.Int64()
	f.headerCalls = append(f.headerCalls, n)
	header, ok := f.headers[n]
	if !ok {
		return nil, fmt.Errorf("header %d not found", n)
	}
	return header, nil
}

func (f *fakeRPCClient) FilterLogs(_ context.Context, q ethereum.FilterQuery) ([]gethtypes.Log, error) {
	from := q.FromBlock.Int64()
	to := q.ToBlock.Int64()
	var out []gethtypes.Log
	for _, log := range f.logs {
		block := int64(log.BlockNumber)
		if block >= from && block <= to {
			out = append(out, log)
		}
	}
	return out, nil
}

func testHeader(number int64) *gethtypes.Header {
	return &gethtypes.Header{
		Number: big.NewInt(number),
		Extra:  []byte(fmt.Sprintf("block-%d", number)),
	}
}

func testBlockLog(block int64, index uint) gethtypes.Log {
	return gethtypes.Log{
		BlockNumber: uint64(block),
		Index:       index,
		TxHash:      common.HexToHash(fmt.Sprintf("0x%064x", block*1000+int64(index)+1)),
	}
}

func TestRunOnceCursorUsesBatchEndBlockHash(t *testing.T) {
	header15 := testHeader(15)
	store := &fakeStore{}
	client := &fakeRPCClient{
		latest:  header15,
		headers: map[int64]*gethtypes.Header{},
		logs:    []gethtypes.Log{testBlockLog(12, 0)},
	}
	idx := newIndexer(Config{
		IndexerName:    "main",
		StartBlock:     blockPtr(10),
		BlockBatchSize: 10,
	}, fakePlugin{}, client, store)

	if err := idx.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if len(store.advances) != 1 {
		t.Fatalf("advances = %+v, want 1", store.advances)
	}
	adv := store.advances[0]
	if adv.blockNumber != 15 {
		t.Fatalf("cursor block = %d, want 15", adv.blockNumber)
	}
	if adv.blockHash != header15.Hash().Hex() {
		t.Fatalf("cursor hash = %s, want batch end block hash %s", adv.blockHash, header15.Hash().Hex())
	}
	if len(client.headerCalls) != 0 {
		t.Fatalf("header calls = %v, want latest header reused", client.headerCalls)
	}
}

func TestRunOnceCursorHashesEachBatchEndBlock(t *testing.T) {
	header12 := testHeader(12)
	header15 := testHeader(15)
	store := &fakeStore{}
	client := &fakeRPCClient{
		latest: header15,
		headers: map[int64]*gethtypes.Header{
			12: header12,
		},
		logs: []gethtypes.Log{
			testBlockLog(10, 0),
			testBlockLog(13, 1),
		},
	}
	idx := newIndexer(Config{
		IndexerName:    "main",
		StartBlock:     blockPtr(10),
		BlockBatchSize: 3,
	}, fakePlugin{}, client, store)

	if err := idx.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if len(store.advances) != 2 {
		t.Fatalf("advances = %+v, want 2", store.advances)
	}
	if store.advances[0].blockNumber != 12 || store.advances[0].blockHash != header12.Hash().Hex() {
		t.Fatalf("first advance = %+v, want block 12 hash %s", store.advances[0], header12.Hash().Hex())
	}
	if store.advances[1].blockNumber != 15 || store.advances[1].blockHash != header15.Hash().Hex() {
		t.Fatalf("second advance = %+v, want block 15 hash %s", store.advances[1], header15.Hash().Hex())
	}
	if len(client.headerCalls) != 1 || client.headerCalls[0] != 12 {
		t.Fatalf("header calls = %v, want [12]", client.headerCalls)
	}
}

func TestIndexerStatusLifecycle(t *testing.T) {
	header := testHeader(15)
	store := &fakeStore{}
	client := &fakeRPCClient{latest: header, headers: map[int64]*gethtypes.Header{}}
	idx := newIndexer(Config{
		IndexerName: "main",
		StartBlock:  blockPtr(10),
	}, fakePlugin{}, client, store)

	s := idx.Status()
	if s.Key != "testnet:0x0000000000000000000000000000000000000abc" || s.ContractID != uuid.MustParse("11111111-1111-1111-1111-111111111111") || s.IndexerName != "main" {
		t.Fatalf("initial status identity = %+v", s)
	}
	if s.State != StateIdle || s.Runs != 0 || s.LastBlock != 0 {
		t.Fatalf("initial status = %+v, want idle with no runs", s)
	}

	if err := idx.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	s = idx.Status()
	if s.State != StateIdle || s.Runs != 1 {
		t.Fatalf("status after run = %+v, want idle with one run", s)
	}
	if s.LastBlock != 15 || s.LastBlockHash != header.Hash().Hex() {
		t.Fatalf("status cursor = %+v, want block 15 with its hash", s)
	}
	if s.LastRunAt.IsZero() || s.LastSuccessAt.IsZero() {
		t.Fatalf("status timestamps not recorded: %+v", s)
	}
	if s.LastError != "" || s.ConsecutiveFails != 0 {
		t.Fatalf("status after success = %+v, want clean", s)
	}
}

func TestIndexerStatusBackoffAndRecovery(t *testing.T) {
	idx := newIndexer(Config{
		IndexerName: "main",
		StartBlock:  blockPtr(0),
	}, fakePlugin{}, nil, &failingStore{&fakeStore{}})

	for want := 1; want <= 2; want++ {
		if err := idx.RunOnce(context.Background()); err == nil {
			t.Fatal("RunOnce with failing store: want error")
		}
		s := idx.Status()
		if s.State != StateBackoff {
			t.Fatalf("state after failure = %s, want backoff", s.State)
		}
		if s.ConsecutiveFails != want {
			t.Fatalf("ConsecutiveFails = %d, want %d", s.ConsecutiveFails, want)
		}
		if s.LastError == "" {
			t.Fatal("LastError is empty after a failed run")
		}
	}

	// Swap in healthy dependencies; the next success must clear the failure state.
	idx.store = &fakeStore{}
	idx.client = &fakeRPCClient{latest: testHeader(10), headers: map[int64]*gethtypes.Header{}}
	if err := idx.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce after recovery: %v", err)
	}
	s := idx.Status()
	if s.State != StateIdle || s.ConsecutiveFails != 0 || s.LastError != "" {
		t.Fatalf("status after recovery = %+v, want idle and clean", s)
	}
}

// ctxErrClient fails every header request with the context's error.
type ctxErrClient struct{ fakeRPCClient }

func (c *ctxErrClient) HeaderByNumber(ctx context.Context, _ *big.Int) (*gethtypes.Header, error) {
	return nil, ctx.Err()
}

func TestIndexerStatusStoppedOnCanceledContext(t *testing.T) {
	idx := newIndexer(Config{IndexerName: "main", StartBlock: blockPtr(0)}, fakePlugin{}, &ctxErrClient{}, &fakeStore{})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := idx.RunOnce(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("RunOnce error = %v, want context.Canceled", err)
	}
	s := idx.Status()
	if s.State != StateStopped {
		t.Fatalf("state after cancellation = %s, want stopped", s.State)
	}
	if s.ConsecutiveFails != 0 {
		t.Fatalf("ConsecutiveFails = %d, want 0 for a shutdown", s.ConsecutiveFails)
	}
}

func TestIndexerKeyUsesLowercaseAddress(t *testing.T) {
	plugin := fakePlugin{address: common.HexToAddress("0x00000000000000000000000000000000000000AB")}
	idx := New(Config{}, plugin, nil, &fakeStore{})
	if want := "testnet:0x00000000000000000000000000000000000000ab"; idx.Key() != want {
		t.Fatalf("Key = %q, want %q", idx.Key(), want)
	}
}

func TestRunOnceStartBlock(t *testing.T) {
	block := func(n int64) *int64 { return &n }
	tests := []struct {
		name        string
		start       *int64
		store       *fakeStore
		wantFrom    int64
		wantLookups int
	}{
		{"cursor wins", block(3), &fakeStore{hasCursor: true, cursorBlock: 7}, 8, 0},
		{"explicit start", block(3), &fakeStore{latest: block(9)}, 3, 0},
		{"explicit zero", block(0), &fakeStore{latest: block(9)}, 0, 0},
		{"nil uses store", nil, &fakeStore{latest: block(9)}, 10, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := &queryRecorder{fakeRPCClient: fakeRPCClient{latest: testHeader(15)}}
			idx := newIndexer(Config{StartBlock: tc.start}, fakePlugin{}, client, tc.store)
			if err := idx.RunOnce(context.Background()); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}
			if client.from != tc.wantFrom || tc.store.latestCalls != tc.wantLookups {
				t.Fatalf("from = %d, lookups = %d; want %d, %d",
					client.from, tc.store.latestCalls, tc.wantFrom, tc.wantLookups)
			}
		})
	}
}

type queryRecorder struct {
	fakeRPCClient
	from int64
}

func (q *queryRecorder) FilterLogs(_ context.Context, f ethereum.FilterQuery) ([]gethtypes.Log, error) {
	q.from = f.FromBlock.Int64()
	return nil, nil
}

func TestRunOnceRejectsBadSetup(t *testing.T) {
	tests := []struct {
		name   string
		plugin fakePlugin
		store  *fakeStore
		want   error
	}{
		{"missing ID", fakePlugin{noID: true}, &fakeStore{}, blockchain.ErrMissingContractID},
		{"wrong flavour", fakePlugin{}, &fakeStore{flavourKey: "other"}, blockchain.ErrFlavourMismatch},
		{"no start block", fakePlugin{}, &fakeStore{}, blockchain.ErrBlockNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			idx := newIndexer(Config{}, tc.plugin, &fakeRPCClient{latest: testHeader(15)}, tc.store)
			if err := idx.RunOnce(context.Background()); !errors.Is(err, tc.want) {
				t.Fatalf("RunOnce error = %v, want %v", err, tc.want)
			}
			if len(tc.store.advances) != 0 {
				t.Fatalf("cursor advanced: %+v", tc.store.advances)
			}
		})
	}
}

func blockPtr(n int64) *int64 { return &n }
