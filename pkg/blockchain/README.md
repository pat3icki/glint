# `blockchain` — Plugin-based EVM contract indexer

A framework for deterministically indexing EVM smart-contract events into
PostgreSQL, built around a plugin interface that isolates each contract family
into its own self-contained sub-package.

`glintdough` is the reference implementation.

---

## Package layout

```
.
├── storage/               # Public Store API, pgx/PostgreSQL implementation, cache and sqlc queries
│   ├── internal/queries/  # sqlc-generated low-level SQL layer (module-internal)
│   ├── migrations/        # golang-migrate versioned PostgreSQL migrations
│   └── docs/              # PostgreSQL schema technical note
├── pkg/
│   ├── blockchain/        # Root framework — Plugin interface, Registry, shared types, sentinel errors
│   │   ├── schema/        # JSON Schema draft 2020-12 compiler/validator
│   │   └── ingest/        # Ordered ingest pipeline (decode → project → save → advance)
│   └── abischema/         # ABI → JSON Schema generator
└── flavours/
    └── glintdough/        # GlintDough ERC-1155 plugin (reference implementation)
        └── config_schema.json
```

EVM RPC access uses go-ethereum's `bind.ContractBackend` interface (satisfied
by `*ethclient.Client` and by simulated backend clients); there is no chain
wrapper package.

### Import rules

| Package | May import | Must NOT import |
|---|---|---|
| `blockchain` | stdlib, go-ethereum types, leaf `schema` package | Any other sub-package |
| `blockchain/schema` | stdlib, jsonschema/v6 | Any other framework package |
| `blockchain/ingest` | `blockchain`, `accounts/abi/bind` | `storage`, sibling plugins |
| `storage` | `blockchain`, `storage/internal/queries`, pgx | `ingest`, `schema`, sibling plugins |
| `storage/internal/queries` | stdlib, pgx (sqlc generated) | All application packages |
| `glintdough` | `blockchain`, go-ethereum | Any sibling plugin |

The root package only imports the leaf `schema` sub-package. `ingest` defines its own
consumer-owned `Store` interface; `storage.IngestService` satisfies it structurally. Sub-packages
never import siblings.

---

## Core concepts

### Plugin

Every contract family implements `blockchain.Plugin`:

```go
type Plugin interface {
    FlavourName()          string    // unique name stored in glint_flavours.flavour_name, e.g. "glintdough"
    ContractID() uuid.UUID            // contract row UUID
    SetContractID(id uuid.UUID)       // call before ingest.New
    DisplayName()   string
    Description()   string
    SchemaVersion() int

    ConfigSchema() json.RawMessage  // JSON Schema for contracts.config
    Address()      common.Address   // deployed contract address for this flavour
    ABI()          abi.ABI          // parsed contract ABI

    EventTypes()  []EventType       // catalogue of events the contract emits
    EntityTypes() []EntityType      // catalogue of derived-state objects maintained

    DecodeEvent(ctx, log) (*DecodedEvent, error)
    Project(ctx, event)  ([]EntityMutation, error)

    FunctionSchema(method string) json.RawMessage // params schema for EncodeCaller, nil if unknown
    EncodeCaller(method string, params any) (output []byte, err error) // ABI-encode calldata only
}
```

A plugin is a self-contained struct: its ABI, topic maps and embedded JSON
Schemas are instance fields guarded by an `RWMutex`. Construct one with `New`,
and register it explicitly from the application (the `server` package).
Importing a plugin package has no side effects.

### Registry

`Registry` is the main framework object. It owns the Ethereum client and all
registered plugins. The server constructs one at startup:

```go
client, err := ethclient.DialContext(ctx, rpcURL)
if err != nil { return err }
defer client.Close()

registry := blockchain.NewRegistry(client)

p := glintdough.New()
p.SetAddress(common.HexToAddress("0xabc..."))
registry.Register(p)

// Look up a plugin at runtime by flavour name ("glintdough")
// or by contract address (ambiguous if the address is registered by
// multiple plugins).
p, err := registry.Lookup(p.FlavourName())

// Iterate all registered plugins (e.g. to seed the DB at startup).
for _, p := range registry.All() { ... }
```

A flavour has exactly two identities: `FlavourName` (unique string) and `FlavourID` (UUID of its `glint_flavours` row). Deployed contracts are identified by `ContractID` / `(network, address)`.

`Register` panics on duplicate flavour names. There are no package-level registration
globals — every operation goes through the `Registry` instance. The same
Any `bind.ContractBackend` (for example `*ethclient.Client` or
`simulated.NewBackend(...).Client()`) can be passed to `ingest.New`; no wrapper
is involved.

### Contract calls

Only the `blockchain` package executes contract calls. A plugin's `EncodeCaller`
method merely encodes a method name and its parameters into calldata using
the plugin's ABI; it never touches an RPC client. The `Registry` already owns
the Ethereum client, so no caller argument is needed.

`Registry.Call` first validates `params` against the schema returned by
`Plugin.FunctionSchema(method)`. Plugins generate those schemas from their ABI
with `pkg/abischema.ExternalFunctionType`; a plugin returning `nil` opts out of
validation. Wide integers must be decimal strings and addresses lowercase
`0x`-prefixed hex, matching the generated schema.

```go
// Positional params are validated against the ABI-generated array schema.
output, err := registry.Call(ctx, "glintdough", "balanceOf", []any{"0xdef...", "7"})
if err != nil { return err }

p, err := registry.Lookup("glintdough")
if err != nil { return err }
values, err := p.ABI().Methods["balanceOf"].Outputs.Unpack(output)
```

`Registry.Call` looks up the plugin, asks `plugin.EncodeCaller` for the calldata, then
uses `bind.NewBoundContract(plugin.Address(), plugin.ABI(), registry.Client(), ...).CallRaw`
against that address. The returned `output` is the raw ABI-encoded result.
Failures are reported via `ErrUnknownMethod`, `ErrInvalidCallArgs` and
`ErrCallFailed`.

`Call` is a read-only `eth_call` simulation. The framework does not sign or
submit state-changing transactions.

### Ingest pipeline

For every EVM log, the `ingest.Indexer` executes these steps **in order**:

```
FilterLogs (batch)
  └── for each log (sorted by block, then log index):
        1. Decode   — plugin.DecodeEvent()        → *DecodedEvent
        2. Project  — plugin.Project()             → []EntityMutation
        3. Save     — store.SaveEvent()             → event ID (event + entities in one tx)
        4. Advance  — store.AdvanceCursor()         (after batch commits)
```

`SaveEvent` is implemented by `storage.IngestService` (`store.Ingest`): it inserts the
event idempotently and upserts all entity mutations in the same PostgreSQL transaction.
Poisoned logs (decode errors) are logged via `slog` and skipped without failing the
batch. Already-ingested logs (`ErrEventAlreadyIngested`) are silently skipped.

### Indexer status

Every `Indexer` reports its process state through `Status()`, which returns a
point-in-time `Status` snapshot:

| Field | Meaning |
|---|---|
| `State` | `idle`, `running`, `backoff` or `stopped` |
| `LastBlock` / `LastBlockHash` | most recent committed cursor |
| `LastRunAt` / `LastSuccessAt` | start of the current or last run / last successful run |
| `LastError` / `ConsecutiveFails` | last run error and back-to-back failure count |
| `Runs` | total `RunOnce` invocations |
| `Key` | `<contract_id>/<indexer_name>`, also returned by `Indexer.Key()` |

`RunOnce` maintains the snapshot itself: it flips to `running` for the duration
of the call, back to `idle` on success, to `backoff` on failure, and to
`stopped` when its context is cancelled. A success clears `LastError` and
resets `ConsecutiveFails`.

### Manager

`Manager` owns the set of indexers and drives them from a bounded goroutine
pool (`github.com/panjf2000/ants/v2`). Register indexers with `Add`, call
`Start` once with the application context, and `Stop` on shutdown:

```go
m := ingest.NewManager(ingest.ManagerConfig{
    PollInterval:   15 * time.Second,
    MaxConcurrency: 8, // ants pool size
    BackoffBase:    5 * time.Second,
    BackoffMax:     5 * time.Minute,
})
if err := m.Add(idx); err != nil { return err }
if err := m.Start(ctx); err != nil { return err }
defer func() {
    shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
    defer cancel()
    _ = m.Stop(shutdownCtx)
}()

for _, s := range m.Statuses() {
    slog.Info("indexer", "key", s.Key, "state", s.State, "block", s.LastBlock)
}
```

One scheduler goroutine wakes on the nearest due time and submits each due
indexer to the pool. Runs of a single indexer never overlap, and
`MaxConcurrency` bounds the total number of concurrent runs. Failed runs are
retried with exponential backoff (`BackoffBase`, doubling up to `BackoffMax`);
successful runs follow the `PollInterval` cadence. `Status(key)`,
`Statuses()` and `Lookup(key)` expose the managed set for health endpoints and
tests, and `Remove(key)` unregisters an indexer without stopping the others.

---

## Sentinel errors

| Sentinel | When returned |
|---|---|
| `ErrPluginNotFound` | `Lookup` can't find a flavour key or contract address |
| `ErrPluginAlreadyRegistered` | `Register` called twice with the same key |
| `ErrUnknownEvent` | `DecodeEvent` can't match `topic0` |
| `ErrInvalidData` | Decoded data fails JSON-Schema validation |
| `ErrEventAlreadyIngested` | Unique constraint on `(contract_id, tx_hash, log_index)` fired |
| `ErrCursorNotFound` | No cursor row exists for a given `contract_id + indexer_name` |
| `ErrUnknownMethod` | `EncodeCaller` can't find the function in the plugin's ABI |
| `ErrInvalidCallArgs` | Call params fail schema validation or ABI input checks |
| `ErrCallFailed` | The underlying `eth_call` or result decoding failed |
| `ErrIndexerExists` | `Manager.Add` was called twice with the same indexer key |
| `ErrIndexerNotFound` | `Manager.Lookup`, `Manager.Status` or `Manager.Remove` got an unknown key |
| `ErrManagerRunning` | `Manager.Start` was called on an already running manager |
| `ErrNilIndexer` | `Manager.Add` was called with a nil indexer |

All errors are designed for use with `errors.Is`.

---

## Sub-packages

### `storage` (public Store API)

Top-level `storage` package owns all PostgreSQL access through `pgx/v5` and the
sqlc-generated `storage/internal/queries` package (hidden behind Go's `internal`
boundary). `storage.New` returns a godo-style `*storage.Store` client with grouped
service interfaces: `Flavour`, `Ingest`, `Events` and `Entities`, and exposes the
low-level sqlc `Queries` querier. The client wraps a `pgxpool.Pool`,
optional go-memdb-backed `MemoryStore` cache and mutex-guarded lifecycle state.
`storage.New` opens the pool; `Store.Migrate` runs pending embedded PostgreSQL migrations
with `golang-migrate` (safe to call on startup).

```go
s, err := storage.New(ctx, storage.Config{
    DSN:   os.Getenv("GLINT_DATABASE_URL"),
    Cache: storage.NewMemoryStore(), // optional ABI schema cache
})
if err != nil { return err }
defer s.Close()

if err := s.Migrate(ctx, true); err != nil { return err }

// Idempotent flavour registration (flavour, event types, entity types).
err = s.Flavour.Register(ctx, plugin)

// Atomic event + entity persistence used by ingest via s.Ingest.
eventID, err := s.Ingest.SaveEvent(ctx, decodedEvent, mutations)

// Idempotent batch upsert + read-through cached reads for ABI schemas.
err = s.Flavour.UpdateABISchemas(ctx, schemas)
schema, err := s.Flavour.GetABISchema(ctx, storage.ABISchemaKey{
    FlavourName: "glintdough", Type: "event", Name: "VoucherMintedSingle",
})

// Cursor management used by ingest.
err = s.Ingest.AdvanceCursor(ctx, contractID, indexerName, blockNum, blockHash)
from, hash, err := s.Ingest.GetCursor(ctx, contractID, indexerName)

// Direct event/entity queries.
snapshot, err := s.Entity.GetEntity(ctx, ref)
```

`s.WithTx` wraps a callback in a PostgreSQL transaction and rolls back on any error. The
transaction-scoped `*Store` exposes the same grouped services and `Queries` bound to the
transaction. Cache invalidations inside a transaction are deferred until the outer
transaction commits. `Close` is idempotent and safe for concurrent callers. `Ping`
verifies connectivity.

### `storage/migrations` and `storage/internal/queries`

| Path | Purpose |
|---|---|
| `storage/migrations/*.up.sql` | Versioned PostgreSQL migrations, applied by `golang-migrate` (embedded with `go:embed`) |
| `storage/migrations/*.down.sql` | Matching rollback migrations |
| `storage/internal/queries/*.sql` | Named SQL statements with sqlc annotations |
| `storage/internal/queries/*.sql.go` | Generated, type-safe Go query methods (`sqlc generate`) |

`sqlc.yaml` configures sqlc with the `postgresql` engine and `pgx/v5` output. It reads
the up migrations as the schema source, so keep migration files and queries in sync.
Regenerate the query package after changing any `.sql` file:

```sh
make generate  # sqlc generate
```

PostgreSQL is the only supported database. The `blockchain` schema owns registry and
chain data; `issuers` lives in `public`.

### `blockchain/schema`

Compiles and validates JSON Schemas (draft 2020-12).

```go
s := schema.MustCompile(rawSchemaJSON) // panics on bad schema — safe at init
err := s.Validate(myData)              // returns descriptive error on failure
```

### `abischema`

Generates draft 2020-12 schemas from a go-ethereum ABI:

```go
events, err := abischema.Generate(&contractABI, abischema.EventType,
        abischema.Options{Flavour: "myflavour"})
calls, err := abischema.Generate(&contractABI, abischema.ExternalFunctionType,
        abischema.Options{Flavour: "myflavour"})
```

`EventType` describes the decoded `Data` object of each event;
`ExternalFunctionType` describes the params accepted by `Registry.Call` —
either a positional array or an object keyed by ABI input name. Both return a
`map[string]json.RawMessage` keyed by ABI name, which `Marshal` renders as one
deterministic document.

### `blockchain/ingest`

Poll-based indexer. Call `RunOnce` on a ticker; it fetches all new logs since
the last cursor position and runs the full pipeline.

```go
plugin.SetContractID(uuid.MustParse("22222222-2222-4222-8222-222222222222"))
startBlock := int64(18_000_000) // leave StartBlock nil to resume from the store

idx := ingest.New(ingest.Config{
    IndexerName:     "main",
    StartBlock:      &startBlock,
    BlockBatchSize:  2000,       // defaults to 2000 if zero
}, plugin, client, storeClient)

err := idx.RunOnce(ctx)
```

The indexer key is `<network>:<lowercase address>`, so a `Manager` accepts one
indexer per contract. Use one plugin instance per contract. A run starts from the
saved cursor, else `StartBlock`, else the block after `Store.GetLatestBlock`.

---

## Reference plugin: `glintdough`

Implements the `GlintDough` ERC-1155 collateral-backed gift card contract.

### Events decoded (18 total)

| Event | Category | Entity mutations |
|---|---|---|
| `TokenAdded` | `collateral_token` | Upserts `collateral_token` |
| `TokenStatusChanged` | `collateral_token` | Updates `is_active` on `collateral_token` |
| `VoucherAdded` | `voucher` | Upserts `voucher`; updates `contract_config.next_token_id` |
| `VoucherToggled` | `voucher` | Updates `is_active` on `voucher` |
| `VoucherMintedSingle` | `mint` | Updates `total_minted` on `voucher` |
| `VouchersMintedBatch` | `mint` | Updates `total_minted` on N `voucher` rows |
| `VoucherRedeemed` | `redeem` | Updates `total_redeemed` on `voucher` |
| `TransferSingle` | `transfer` | Upserts `voucher_balance` for sender and recipient |
| `TransferBatch` | `transfer` | Upserts `voucher_balance` for sender and recipient × N |
| `PhysicalCardRegistered` | `physical_card` | Upserts `physical_card` |
| `MinterRoleGranted` | `role` | Upserts `role_assignment` (MINTER_ROLE) |
| `RoleGranted` | `role` | Upserts `role_assignment` |
| `RoleRevoked` | `role` | Updates `granted=false` on `role_assignment` |
| `RoleAdminChanged` | `role` | No entity mutations |
| `FeesAddressUpdated` | `config` | Updates `fees_address` on `contract_config` |
| `Paused` | `status` | Sets `contract_status.paused = true` |
| `Unpaused` | `status` | Sets `contract_status.paused = false` |
| `URI` | `uri` | Upserts `uri` |

### Entity types (8 total)

| Entity type | Key | Description |
|---|---|---|
| `collateral_token` | token string key | Registered ERC-20 collateral tokens |
| `voucher` | ERC-1155 token ID | Gift card denominations |
| `voucher_balance` | `<holder>:<token_id>` | Per-holder balances (source of truth: TransferSingle/Batch) |
| `role_assignment` | `<role_bytes32>:<account>` | AccessControl role membership |
| `contract_status` | `singleton` | Paused / unpaused state |
| `contract_config` | `singleton` | `next_token_id` and `fees_address` |
| `physical_card` | `keccak256(serial)` | Registered physical gift cards |
| `uri` | ERC-1155 token ID | Metadata URIs |

### Registration

The server constructs and registers the plugin explicitly:

```go
import "github.com/pat3icki/glint/pkg/glintdough"

registry := blockchain.NewRegistry(client)

p := glintdough.New()
p.SetAddress(common.HexToAddress("0xabc..."))
registry.Register(p)
```

### Contract calls

`plugin.EncodeCaller(method, params)` ABI-encodes any function in the GlintDough ABI by
name, including `paused`, `exists`, `balanceOf`, `balanceOfBatch`,
`collateralTokens`, `getToken`, `getTokenByAddress`, `uri` and `vouchers`.
Arguments are matched against the ABI inputs, so no per-method Go handlers are
needed. The actual `eth_call` is executed by `registry.Call`, using the client
owned by the registry.

---

## Writing a new plugin

1. Create `pkg/<name>/` — never import `glintdough` or any sibling.
2. Keep all state on the plugin struct (ABI, schemas, lookup maps) and guard it
   with an `RWMutex`; avoid package-level mutable variables and `init()`.
3. Implement `blockchain.Plugin` (all 13 methods, including `Address`,
   `EncodeCaller` and `FunctionSchema`).
4. Generate each event's `DataSchema` from the ABI with `pkg/abischema` and
   store it on the plugin in `New`. Derived entity types have no ABI-defined
   schema, so only their names and descriptions are published.
5. Register the plugin from `server` with `registry.Register(p)`, after setting
   its deployed address and constructing `registry := blockchain.NewRegistry(client)`.
6. Call `store.Flavour.Register(ctx, plugin)` at application startup to
   idempotently write the plugin's metadata to the database.

---

## Conventions

- All EVM addresses and hashes stored/returned as **lowercase `0x`-prefixed hex**.
- `context.Context` is the first argument of every method that may block.
- `log/slog` for structured logging — no `fmt.Println` or `log.Printf`.
- Sentinel errors only — no ad-hoc `errors.New` outside `errors.go`.
- No raw SQL outside `storage/internal/queries` (schema DDL lives in `storage/migrations`). All database access goes through `storage.Store`; EVM RPC calls go through `bind.ContractBackend`.
- No `panic` outside `Register` (duplicate key) and parsing baked-in assets in
  `New`. Registration is explicit in `server`, never an `init()` side effect.

---

## License

MIT — see [SPDX-License-Identifier](https://spdx.org/licenses/MIT.html) headers.
