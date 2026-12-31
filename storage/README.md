# `storage`

`storage` is Glint's public PostgreSQL persistence layer. It provides a godo-style client (`*storage.Store`) with grouped services over `pgx/v5`, sqlc-generated queries, embedded `golang-migrate` migrations, and an optional in-memory ABI schema cache.

## API shape

```go
s, err := storage.New(ctx, storage.Config{
    DSN:   os.Getenv("GLINT_DATABASE_URL"),
    Cache: storage.NewMemoryStore(), // optional
})
if err != nil {
    return err
}
defer s.Close()

if err := s.Migrate(ctx, true); err != nil { // apply embedded migrations
    return err
}
if err := s.Ping(ctx); err != nil {
    return err
}
```

`New` opens and pings a PostgreSQL pool. It does **not** apply migrations.
`Migrate` applies pending embedded migrations from `storage/migrations` and is safe to call on startup.
`Close` is idempotent and safe for concurrent callers.

## Services

`Store` exposes bound service snapshots (initialized by `New` / `WithTx`; do not reassign):

| Field | Purpose |
|---|---|
| `Store.Flavour` | Flavour registration and ABI schema reads/writes |
| `Store.Ingest` | Atomic ingest persistence boundary (`SaveEvent`, cursor get/advance) |
| `Store.Event` | Direct event operations |
| `Store.Entity` | Direct entity operations |
| `Store.Queries` | Raw sqlc `queries.Querier` bound to the same store/transaction |

### Flavour

```go
err := s.Flavour.Register(ctx, plugin)

err = s.Flavour.UpdateABISchemas(ctx, []storage.ABISchema{{
    FlavourName: "glintdough", // Plugin.FlavourName(), matches glint_flavours.flavour_name
    Type:        "event",     // event | function | error
    Name:        "VoucherMintedSingle",
    Data:        json.RawMessage(`{"type":"object"}`),
}})

schema, err := s.Flavour.GetABISchema(ctx, storage.ABISchemaKey{
    FlavourName: "glintdough",
    Type:        "event",
    Name:        "VoucherMintedSingle",
})

schemas, err := s.Flavour.ListABISchemas(ctx, "glintdough", "event")
```

- `Register` is idempotent and upserts flavour/event/entity type metadata in a transaction.
- `UpdateABISchemas` validates input and upserts atomically (upsert-only; rows not in the input are left untouched). For `Type: "function"` rows, `CallKind` (`caller`/`transact`) and `StateMutability` (`pure`/`view`/`nonpayable`/`payable`) must be set consistently (see `pkg/abischema.MethodMeta`); event/error rows use `none`/`none`.
- ABI schema reads are read-through cached when `Config.Cache` is configured.

### Ingest

```go
eventID, err := s.Ingest.SaveEvent(ctx, decodedEvent, mutations)

flavour, err := s.Ingest.GetFlavour(ctx, contractID)
latest, err := s.Ingest.GetLatestBlock(ctx, contractID)

block, hash, err := s.Ingest.GetCursor(ctx, contractID, indexerName)
err = s.Ingest.AdvanceCursor(ctx, contractID, indexerName, blockNumber, blockHash)
```

- `SaveEvent` inserts the event and applies entity mutations atomically in one transaction.
- `GetLatestBlock` takes the higher of the highest cursor and the newest event block minus one, then falls back to `deployed_block - 1`. It returns `blockchain.ErrBlockNotFound` when none exists.
- Duplicate events return `blockchain.ErrEventAlreadyIngested`.
- `storage.IngestService` satisfies `pkg/blockchain/ingest.Store`.

### Event / Entity

```go
eventID, err := s.Event.InsertEvent(ctx, decodedEvent)

err = s.Entity.UpsertEntity(ctx, &mutation)
snap, err := s.Entity.GetEntity(ctx, blockchain.EntityRef{
    ContractID: contractID,
    EntityType: "thing",
    EntityKey:  "key-1",
})
```

`InsertEvent` returns `blockchain.ErrEventAlreadyIngested` for duplicates.
`SaveEvent` is preferred when an event and its projections must be persisted atomically.

### Raw queries

`Store.Queries` exposes the generated sqlc `Querier` for low-level cases:

```go
rows, err := s.Queries.ListABISchemas(ctx, queries.ListABISchemasParams{
    Flavour: "glintdough",
    Type:    "event",
})
```

Use typed services for normal application flows. Raw `Queries` bypasses service-level cache coordination (for example, ABI schema cache invalidation/generation guards).

## Transactions

```go
err := s.WithTx(ctx, func(tx *storage.Store) error {
    _, err := tx.Event.InsertEvent(ctx, event)
    if err != nil {
        return err
    }
    return tx.Entity.UpsertEntity(ctx, mutation)
})
```

- Nested `WithTx` calls reuse the active transaction.
- The callback receives a transaction-scoped `*Store` whose `Flavour/Ingest/Event/Entity/Queries` are bound to that transaction.
- Cache invalidations queued during a transaction are applied only after the outer transaction commits.
- Transactions bypass the ABI schema cache for reads/writes that need transaction visibility.

## Migrations

- Migration files live in `storage/migrations` (`*.up.sql` / `*.down.sql`).
- Migrations are embedded with `go:embed` and executed by `Store.Migrate`.
- `golang-migrate` tracks applied versions in `public.schema_migrations`.
- `Migrate` is safe to run on every startup; it returns no error when there are no pending migrations.
- `Migrate` cannot be called on a transaction-scoped store.

Add schema changes as new ordered migration pairs, then regenerate sqlc:

```sh
sqlc generate
# or
make generate
```

## Cache

`MemoryStore` is an optional in-process ABI schema cache backed by `hashicorp/go-memdb`.

```go
cache := storage.NewMemoryStore()
s, err := storage.New(ctx, storage.Config{DSN: dsn, Cache: cache})
```

Behavior:
- read-through on `GetABISchema` / `ListABISchemas`;
- group-aware invalidation on ABI schema updates and flavour registration;
- invalidations deferred until transaction commit;
- generation guard prevents stale read-through fills from racing invalidations;
- process-local (not shared across processes) and ABI-schema-only.

## Configuration

```go
type Config struct {
    DSN      string       // required PostgreSQL DSN
    MaxConns int32        // optional pgxpool max connections
    MinConns int32        // optional pgxpool min connections
    Cache    *MemoryStore // optional ABI schema cache
    Logger   *slog.Logger // optional; defaults to slog.Default()
}
```

## Errors and invariants

- `storage.ErrABISchemaNotFound` — ABI schema key does not exist.
- `blockchain.ErrEventAlreadyIngested` — duplicate event insert.
- `blockchain.ErrCursorNotFound` — cursor row missing.
- `SaveEvent` does not mutate the caller's `[]blockchain.EntityMutation` slice.
- Service methods return errors when the store is closed.

## Layout

```text
storage/
├── store.go                 # Public Store client, services, config
├── store_impl.go            # Store implementation, tx/cache/lifecycle
├── migrate.go               # Embedded golang-migrate runner
├── migrations/              # Versioned SQL migrations (*.up.sql/*.down.sql)
├── memory.go                # go-memdb ABI schema cache
├── abischema.go             # ABI schema types/validation
├── internal/queries/        # sqlc-generated querier/models (internal)
└── docs/schema-technical-note.md
```

## Testing

Unit/package tests:

```sh
go test ./storage ./pkg/blockchain/ingest
```

PostgreSQL integration tests (skipped unless DSN is set):

```sh
export GLINT_TEST_DATABASE_URL='postgres://postgres:postgres@localhost:5432/glint_test?sslmode=disable'
go test ./storage -count=1
```

Race check (with PostgreSQL available):

```sh
GLINT_TEST_DATABASE_URL='...' go test -race ./storage ./pkg/blockchain/ingest
```
