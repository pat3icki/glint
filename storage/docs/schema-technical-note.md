# Glint Ecosystem: Database Schema Technical Note (PostgreSQL)

## 1. Overview

The Glint schema is a **PostgreSQL** database that stores, decodes and derives state from EVM smart-contract activity. It is **flavour-agnostic**: no table is specific to one contract type. Instead, the kinds of contracts the platform supports ("flavours"), the events they emit and the state objects derived from those events are described as **data** in a registry. The application reads that registry to decide how to decode, validate and store everything else.

| PostgreSQL schema | Objects | Purpose |
|---|---|---|
| `blockchain` | domains, flavours, contracts, events, entities, cursors, tokens, ABI schemas | Registry and chain data |
| `public` | `issuers` | Platform users |

Conventions used throughout:

- Addresses and hashes use PostgreSQL domains (`blockchain.evm_address`, `blockchain.evm_hash32`) enforcing lowercase `0x`-prefixed hex. UUIDs are generated with `gen_random_uuid()` or by the application.
- JSON documents are stored as **JSONB** and shape-checked with `jsonb_typeof(...)`.
- Timestamps use **TIMESTAMPTZ**; unknown timestamps/hashes are SQL `NULL` rather than empty-string sentinels.
- There are **no `created_at` / `updated_at` columns** and no audit-log triggers; the schema does not maintain row history.
- Versioned migrations live in `storage/migrations` (`*.up.sql` / `*.down.sql`), are embedded with `go:embed`, and are applied by `Store.Migrate` using `golang-migrate` (safe to call on startup). Applied versions are tracked in `public.schema_migrations`.
- PostgreSQL does not validate JSON Schema natively, so the **application validates JSON writes** against the schemas stored in the registry.
- All application queries live in `storage/internal/queries/*.sql` and are generated with `sqlc generate` (`sqlc.yaml`, engine `postgresql`, `pgx/v5`). Callers use the public `*storage.Store` client and its `Flavour`, `Ingest`, `Events` and `Entities` services. `Store.Queries` exposes the raw sqlc `Querier` for low-level cases, but higher-level code should prefer the typed services.

---

## 2. Entity relationship summary

```mermaid
erDiagram
    ISSUERS ||--o{ CONTRACTS : "owns (RESTRICT)"
    GLINT_FLAVOURS ||--o{ CONTRACTS : "instantiated as (RESTRICT)"
    GLINT_FLAVOURS ||--o{ FLAVOUR_EVENT_TYPES : "defines (CASCADE)"
    GLINT_FLAVOURS ||--o{ FLAVOUR_ENTITY_TYPES : "defines (CASCADE)"
    GLINT_FLAVOURS ||--o{ FLAVOUR_ABI_SCHEMAS : "documents (CASCADE)"
    CONTRACTS ||--o{ CONTRACT_EVENTS : "emits (CASCADE)"
    CONTRACTS ||--o{ CONTRACT_ENTITIES : "holds (CASCADE)"
    CONTRACTS ||--o{ EVENT_INGESTION_CURSORS : "tracked by (CASCADE)"
    FLAVOUR_EVENT_TYPES ||--o{ CONTRACT_EVENTS : "types (RESTRICT)"
    FLAVOUR_ENTITY_TYPES ||--o{ CONTRACT_ENTITIES : "types (RESTRICT)"
    CONTRACT_EVENTS |o--o{ CONTRACT_ENTITIES : "last_event_id (SET NULL)"

    ISSUERS {
        uuid id PK
        varchar email UK "unique on LOWER(email)"
        text password_hash
        varchar organization_name
    }
    GLINT_FLAVOURS {
        uuid id PK
        varchar flavour_name UK
        jsonb abi
        jsonb config_schema
        int schema_version
    }
    FLAVOUR_EVENT_TYPES {
        uuid flavour_id PK, FK
        varchar event_type PK
        varchar category
        evm_hash32 topic0
        jsonb data_schema
    }
    FLAVOUR_ENTITY_TYPES {
        uuid flavour_id PK, FK
        varchar entity_type PK
        text description
        jsonb state_schema
    }
    FLAVOUR_ABI_SCHEMAS {
        text flavour PK, FK
        text type PK
        text name PK
        jsonb data
    }
    CONTRACTS {
        uuid id PK
        uuid issuer_id FK
        uuid flavour_id FK
        varchar evm_network
        evm_address evm_contract_address
        jsonb config
    }
    CONTRACT_EVENTS {
        bigserial id PK
        uuid contract_id FK
        uuid flavour_id FK
        varchar event_type FK
        evm_hash32 tx_hash
        int log_index
        bigint block_number
        jsonb data
    }
    CONTRACT_ENTITIES {
        uuid contract_id PK, FK
        varchar entity_type PK, FK
        varchar entity_key PK
        uuid flavour_id FK
        jsonb state
        bigint last_event_id FK
    }
    EVENT_INGESTION_CURSORS {
        uuid contract_id PK, FK
        varchar indexer_name PK
        bigint last_block_number
        evm_hash32 last_block_hash
    }
    TOKENS {
        uuid id PK
        varchar evm_network
        evm_address smart_contract
        varchar symbol
        int decimals
    }
```

**Reading the diagram**

| Group | Tables | Role |
|---|---|---|
| Registry | `blockchain.glint_flavours`, `blockchain.flavour_event_types`, `blockchain.flavour_entity_types` | Flavours, their events and derived-state types, with JSON Schemas |
| ABI metadata | `blockchain.flavour_abi_schemas` | Generated JSON Schema documents from `pkg/abischema` |
| Platform | `issuers`, `blockchain.contracts`, `blockchain.tokens` | Who deploys what, and where |
| Chain data | `blockchain.contract_events`, `blockchain.contract_entities`, `blockchain.event_ingestion_cursors` | Decoded logs, derived state, indexer progress |

Notes:

- `contract_events` and `contract_entities` also reference `contracts (id, flavour_id)` as a composite key, so a row's flavour always matches its contract's flavour.
- A flavour is identified only by `flavour_name` (`Plugin.FlavourName()`, e.g. `"glintdough"`) and `id` (`FlavourID`, UUID). There is no separate per-contract "flavour key"; deployed contracts are identified by `ContractID` / `(evm_network, evm_contract_address)`.
- `flavour_abi_schemas.flavour` references `glint_flavours.flavour_name`. It matches the first segment of generated schema `$id` values and is named `FlavourName` on `ABISchema`, `ABISchemaKey`, `blockchain.ABISchema`, and `abischema.Options`.
- `tokens` is a standalone reference table with no foreign keys.

---

## 3. Shared infrastructure

### 3.1 Domains and constraints

- `blockchain.evm_address`: `VARCHAR(42)` checked against `^0x[0-9a-f]{40}$`.
- `blockchain.evm_hash32`: `VARCHAR(66)` checked against `^0x[0-9a-f]{64}$`.
- JSON payload columns carry `jsonb_typeof(...) = 'object'` (or `'array'` for `contract_events.topics`) CHECK constraints. Full JSON Schema validation happens in the application.
- Foreign keys are enforced by PostgreSQL; composite keys prevent cross-flavour inconsistencies.

### 3.2 Execution model

- `storage.New` parses the PostgreSQL DSN, opens a `pgxpool.Pool` and pings it. `Store.Migrate` runs pending embedded migrations through `golang-migrate` (`database/pgx/v5` driver, `source/iofs`, advisory lock, `public.schema_migrations` version table).
- `*storage.Store` is a godo-style client exposing `Flavour`, `Ingest`, `Event` and `Entity` service interfaces, plus a raw sqlc `Queries` querier. Service fields/`Queries` are bound snapshots initialized by `New`/`WithTx` and must not be reassigned. `WithTx` binds a transaction-scoped client whose services and `Queries` use the active transaction; nested calls reuse it. `Ping` checks connectivity; `Close` is idempotent.
- `MemoryStore` caches ABI schema rows in a `hashicorp/go-memdb` database. Reads are read-through; cache invalidation for writes inside a transaction is deferred until the outer transaction commits. Transactions bypass the cache so they see their own writes. A cache generation counter ensures a read racing with an invalidation cannot repopulate stale data.
- A `sync.RWMutex` inside the store's shared state guards `Close` idempotency, cache generation and cache coordination; it is never held across SQL calls or transaction callbacks.

---

## 4. Tables

### 4.1 Registry tables (the dynamic core)

#### `blockchain.glint_flavours`
The root of the registry. One row per supported contract type.

| Column | Purpose |
|---|---|
| `id` | UUID primary key (`gen_random_uuid()` default) |
| `flavour_name` | Unique flavour name (e.g. `glintdough`) |
| `display_name` | Unique human-readable name |
| `description` | Free text (nullable) |
| `abi` | Full contract ABI (JSONB array) |
| `config_schema` | JSON Schema for `contracts.config` (JSONB object) |
| `schema_version` | Version counter for the flavour definition (> 0) |
| `is_active` | Soft switch to disable a flavour without deleting it |

`Store.Flavour.Register` upserts this row and its event/entity types in one transaction.

#### `blockchain.flavour_event_types`
Every event a flavour can emit. Composite PK `(flavour_id, event_type)`.

| Column | Purpose |
|---|---|
| `event_type` | Flavour-defined event name |
| `category` | Free-form grouping |
| `topic0` | `keccak256` of the event signature, used to route a raw log to its event type |
| `abi_fragment` | ABI entry for this event (JSONB, nullable) |
| `data_schema` | JSON Schema for `contract_events.data` |
| `schema_version`, `is_active` | Versioning and soft-disable |

A partial unique index on `(flavour_id, topic0)` (where `topic0 IS NOT NULL`) allows one event type per signature within a flavour. Cascades on flavour deletion.

#### `blockchain.flavour_entity_types`
Derived state objects maintained from events. Composite PK `(flavour_id, entity_type)`.

| Column | Purpose |
|---|---|
| `entity_type` | Flavour-defined name of the object type |
| `description` | What the object represents |
| `state_schema` | JSON Schema for `contract_entities.state` |
| `schema_version`, `is_active` | Versioning and soft-disable |

### 4.2 ABI schema table

#### `blockchain.flavour_abi_schemas`
Generated ABI JSON Schema documents, one row per ABI item. Composite PK `(flavour, type, name)`.

| Column | Purpose |
|---|---|
| `flavour` | Flavour name (`REFERENCES glint_flavours(flavour_name) ON DELETE CASCADE`) |
| `type` | `event`, `function` or `error` |
| `name` | ABI event/method/error name |
| `data` | Generated JSON Schema document (JSONB object) |
| `call_kind` | `none` for event/error; `caller` (pure/view) or `transact` (nonpayable/payable) for functions |
| `state_mutability` | `none` for event/error; `pure`, `view`, `nonpayable` or `payable` for functions |

Check constraints keep the two metadata columns consistent with `type` and with each other. Existing function rows default to `('none', 'none')` until re-upserted from the plugin ABI.

`Store.Flavour.UpdateABISchemas(ctx, []ABISchema)` validates the slice and upserts all rows atomically inside a transaction. `UpdateABISchemas` is upsert-only; existing rows not mentioned in the slice are left untouched. `Store.Flavour.GetABISchema` and `Store.Flavour.ListABISchemas` use read-through caching via `MemoryStore`.

### 4.3 Platform tables

#### `public.issuers`
Accounts that deploy and own contracts.

| Column | Purpose |
|---|---|
| `id` | UUID primary key |
| `display_name` | Optional unique public name |
| `email` | Login identifier, unique case-insensitively via `LOWER(email)` |
| `password_hash` | Credential hash |
| `organization_name`, `description`, `website` | Profile information |

#### `blockchain.tokens`
Optional generic ERC-20 reference data, scoped per network. Unique on `(evm_network, smart_contract)`; `decimals` is checked to be 0–77; partial index for active rows.

### 4.4 Deployment table

#### `blockchain.contracts`
One row per deployed contract instance: deployment metadata in typed columns, flavour-specific parameters in a JSON `config` column.

| Column | Purpose |
|---|---|
| `issuer_id` | Owner (`ON DELETE RESTRICT`) |
| `flavour_id` | The flavour this contract is an instance of (`ON DELETE RESTRICT`) |
| `name` | Display name |
| `evm_network`, `evm_contract_address` | Where it lives; unique together |
| `deployment_tx_hash`, `deployed_block` | Provenance and indexer start point (both nullable) |
| `config` | Flavour-specific configuration (JSONB object), validated against `config_schema` |
| `config_schema_version` | Flavour schema version used to validate `config` (nullable) |

`unique_contract_id_flavour (id, flavour_id)` allows child tables to reference both columns, guaranteeing a child row's flavour matches its contract's flavour.

### 4.5 Chain data tables

#### `blockchain.contract_events`
One row per on-chain log, raw and decoded together: the append-only record of what happened on chain.

| Column | Purpose |
|---|---|
| `id` | `BIGSERIAL PRIMARY KEY` |
| `contract_id`, `flavour_id` | Owning contract (composite FK, cascades on delete) |
| `event_type` | Must exist in `flavour_event_types` for this flavour (composite FK, `RESTRICT`) |
| `schema_version` | Version of `data_schema` used for this row |
| `tx_hash`, `log_index` | Log identity; unique with `contract_id`, making ingestion idempotent |
| `block_number`, `block_hash`, `block_timestamp` | Chain position and chain time (`block_hash`/`block_timestamp` nullable) |
| `emitter` | Address that emitted the log |
| `topics` | Raw topics (JSONB array) |
| `data` | Decoded payload (JSONB object) |

Indexes cover access by contract/block, contract/type, flavour/type, tx hash and timestamp; a GIN index supports JSONB path queries on `data`.

#### `blockchain.contract_entities`
Generic derived state: one row per object, keyed by `(contract_id, entity_type, entity_key)`.

| Column | Purpose |
|---|---|
| `entity_type` | Must exist in `flavour_entity_types` for this flavour (composite FK, `RESTRICT`) |
| `entity_key` | Flavour-defined identifier of the object |
| `state` | Current state (JSONB object) |
| `schema_version` | Version of `state_schema` used |
| `last_event_id` | Event that last changed this entity (`ON DELETE SET NULL`, nullable) |
| `last_block` | Block of the last change (nullable) |

Indexed by `(flavour_id, entity_type)` and a GIN index on `state`.

#### `blockchain.event_ingestion_cursors`
Indexer progress, one row per `(contract_id, indexer_name)`.

| Column | Purpose |
|---|---|
| `indexer_name` | Allows several independent indexers (live, backfill) per contract |
| `last_block_number` | Last block processed (>= 0) |
| `last_block_hash` | Hash of that block (nullable), useful for reorg detection |

### 4.6 `contract_events` vs `contract_entities`

**Events record what happened. Entities record what is true now.**

| Aspect | `blockchain.contract_events` | `blockchain.contract_entities` |
|---|---|---|
| Question answered | "What happened, and when?" | "What is the current state of object X?" |
| Nature | Immutable history, one row per log | Mutable current state, one row per object |
| Write pattern | Append-only, never updated | Updated in place as events arrive |
| Row identity | `(contract_id, tx_hash, log_index)` | `(contract_id, entity_type, entity_key)` |
| Validated by | event type's `data_schema` | entity type's `state_schema` |
| Source of truth? | **Yes** | **No**, it is derived |
| Rebuildable? | Only by re-reading the chain | Yes, by replaying events |
| Traceability | `block_number`, `block_hash`, `block_timestamp` | `last_event_id`, `last_block` |

Each event is stored once. If it affects an object, the program updates that object's entity row and records which event did so. If entities are ever wrong, the table can be truncated and rebuilt by replaying events in `(block_number, log_index)` order.

---

## 5. A dynamic schema system

Adding a new contract type, event or derived-state object requires **no DDL** — only rows in the registry.

### 5.1 A registry that describes the data

| Registry column | Validates |
|---|---|
| `blockchain.glint_flavours.config_schema` | `blockchain.contracts.config` |
| `blockchain.flavour_event_types.data_schema` | `blockchain.contract_events.data` |
| `blockchain.flavour_entity_types.state_schema` | `blockchain.contract_entities.state` |

Each holds a JSON Schema document, so the registry is a machine-readable data dictionary inside the database.

### 5.2 Generic storage tables with JSONB payloads

`contracts`, `contract_events` and `contract_entities` have fixed typed columns for universal data (identity, chain position, ownership) and one JSONB column for flavour-specific data (`config`, `data`, `state`). New flavours reuse the same physical tables.

### 5.3 Referential integrity tied to the registry

- `contract_events (flavour_id, event_type)` must exist in `flavour_event_types`.
- `contract_entities (flavour_id, entity_type)` must exist in `flavour_entity_types`.
- Both reference `contracts (id, flavour_id)`, so a row's `flavour_id` must equal its contract's `flavour_id`.
- Registry rows are protected with `ON DELETE RESTRICT` where instance data depends on them.

### 5.4 Versioning

Registry rows carry `schema_version`; instance rows record the version they were validated against. `is_active` flags retire definitions without deleting history.

### 5.5 Runtime flow

1. **Register a flavour.** `Store.Flavour.Register` upserts ABI and `config_schema`, then event and entity types in one transaction.
2. **Publish ABI schemas.** `Store.Flavour.UpdateABISchemas` upserts generated event/function/error JSON Schemas; cache invalidations run after commit.
3. **Deploy a contract.** Insert into `blockchain.contracts` after validating `config`.
4. **Ingest logs.** Match each log's `topic0` to an `event_type`, decode, validate and call `SaveEvent` (event insert + entity mutations in one transaction). The unique `(contract_id, tx_hash, log_index)` key makes re-ingestion safe; cursors record progress.
5. **Derive state.** Apply events to upsert `blockchain.contract_entities`, recording `last_event_id` and `last_block`.

### 5.6 Illustrative example

```sql
INSERT INTO blockchain.glint_flavours
    (flavour_name, display_name, abi, config_schema)
VALUES ('example_vault', 'Example Vault', '[]'::jsonb,
        '{"type":"object","required":["asset"],"properties":{"asset":{"type":"string"}}}');

INSERT INTO blockchain.flavour_event_types
    (flavour_id, event_type, category, topic0, data_schema)
SELECT id, 'Deposited', 'funds', '0x<keccak256 of the signature>',
       '{"type":"object","required":["user","amount"]}'
FROM blockchain.glint_flavours WHERE flavour_name = 'example_vault';

INSERT INTO blockchain.flavour_entity_types (flavour_id, entity_type, state_schema)
SELECT id, 'position', '{"type":"object","required":["balance"]}'
FROM blockchain.glint_flavours WHERE flavour_name = 'example_vault';

INSERT INTO blockchain.flavour_abi_schemas (flavour, type, name, data)
VALUES ('example_vault', 'event', 'Deposited', '{"type":"object"}');
```

After this, the indexer can ingest `Deposited` events and maintain `position` entities for any contract of that flavour with no schema change.

---

## 6. Design decisions and trade-offs

| Decision | Rationale | Trade-off |
|---|---|---|
| PostgreSQL instead of SQLite | Concurrent access, JSONB/GIN indexing, domains and UUID defaults; suitable for multi-process deployments | Requires a PostgreSQL service and connection configuration |
| `pgx/v5` + sqlc | Native PostgreSQL protocol, typed generated queries, public `Store` interface hides low-level queries | Query code must be regenerated after `.sql` changes |
| JSON Schema validated in the application | PostgreSQL has no native JSON Schema validation; schemas stay dynamic data | Database enforces only object/array shape via `jsonb_typeof` |
| Composite keys for flavour consistency | The database prevents cross-flavour data | Wider keys and foreign keys |
| `gen_random_uuid()` defaults | Inserts need not supply IDs; application may still supply explicit UUIDs | Requires PostgreSQL 13+ (or `pgcrypto` on older versions) |
| Lowercase address/hash domains | Consistent matching, no case-related duplicates | Writers must normalise before insert |
| Process-local ABI schema cache | Avoids repeated reads of immutable metadata | Writes in another process are not visible until local invalidation/TTL; add TTL or LISTEN/NOTIFY for multi-instance deployments |

---

## 7. Operational notes

- `storage.New(ctx, cfg)` opens the PostgreSQL store and requires `cfg.DSN` (for example `postgres://postgres:postgres@localhost:5432/glint?sslmode=disable`). Call `Store.Migrate(ctx, true)` to apply pending migrations from `storage/migrations` using `golang-migrate`.
- Integration tests use `GLINT_TEST_DATABASE_URL` and are skipped when it is unset. Point it at a disposable database; the test helpers drop and recreate the `blockchain` schema, `issuers` table and `public.schema_migrations` table.
- Deleting a contract cascades to its events, entities and cursors.
- Event/entity types cannot be deleted while events/entities use them (`RESTRICT`). Set `is_active = false` to retire them instead.
- When schemas change, bump `schema_version` and keep the old semantics available so historical rows remain readable.
- `last_block_hash` in the cursor table can be compared against the chain to detect reorgs, after which affected events and entities can be rolled back and replayed.
- Add future schema changes as ordered `storage/migrations/*.up.sql` / `*.down.sql` files with `golang-migrate`; regenerate query code after editing `storage/internal/queries` or migrations: `sqlc generate` (or `make generate`).
