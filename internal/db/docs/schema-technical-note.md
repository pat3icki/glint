# Glint Ecosystem: Database Schema Technical Note (v5, SQLite)

## 1. Overview

The Glint schema is a **SQLite** database that stores, decodes and derives state from EVM smart-contract activity. It is **flavour-agnostic**: no table is specific to one contract type. Instead, the kinds of contracts the platform supports ("flavours"), the events they emit and the state objects derived from those events are described as **data** in a registry. The application reads that registry to decide how to decode, validate and store everything else.

SQLite has no user-defined schemas, so the former PostgreSQL schemas are represented by table-name prefixes:

| Former schema | SQLite objects | Purpose |
|---|---|---|
| `blockchain` | `blockchain_*` tables | Registry, contracts, raw events, derived entities, cursors, tokens |
| `schema_logs` | `audit_logs` | The audit trail |
| `public` | `issuers` | Platform users |
| — | `app_context` | Transaction actor used by audit triggers |

Conventions used throughout:

- Addresses, hashes and UUIDs are stored as lowercase `0x`-prefixed hex / canonical UUID **TEXT**. Normalisation is the application's responsibility (SQLite has no PostgreSQL domains).
- JSON documents are stored as **TEXT** and shape-checked with SQLite's JSON1 functions (`json_type`).
- There are **no `created_at` / `updated_at` columns**. Row history lives in `audit_logs`, written by triggers.
- The script is **idempotent** (`IF NOT EXISTS`, `INSERT OR IGNORE`), and is applied automatically by `store.New` via `go:embed`.
- SQLite does not validate JSON Schema natively, so the **application validates JSON writes** against the schemas stored in the registry.
- The DDL lives in `internal/db/schema/sqlite.sql`; all application queries live in `internal/db/queries` and are generated with `sqlc generate` (`sqlc.yaml`, engine `sqlite`).

---

## 2. Entity relationship summary

```mermaid
erDiagram
    ISSUERS ||--o{ CONTRACTS : "owns (RESTRICT)"
    GLINT_FLAVOURS ||--o{ CONTRACTS : "instantiated as (RESTRICT)"
    GLINT_FLAVOURS ||--o{ FLAVOUR_EVENT_TYPES : "defines (CASCADE)"
    GLINT_FLAVOURS ||--o{ FLAVOUR_ENTITY_TYPES : "defines (CASCADE)"
    CONTRACTS ||--o{ CONTRACT_EVENTS : "emits (CASCADE)"
    CONTRACTS ||--o{ CONTRACT_ENTITIES : "holds (CASCADE)"
    CONTRACTS ||--o{ EVENT_INGESTION_CURSORS : "tracked by (CASCADE)"
    FLAVOUR_EVENT_TYPES ||--o{ CONTRACT_EVENTS : "types (RESTRICT)"
    FLAVOUR_ENTITY_TYPES ||--o{ CONTRACT_ENTITIES : "types (RESTRICT)"
    CONTRACT_EVENTS |o--o{ CONTRACT_ENTITIES : "last_event_id (SET NULL)"

    ISSUERS {
        text id PK
        text email UK "unique on LOWER(email)"
        text password_hash "excluded from audit"
        text organization_name
    }
    GLINT_FLAVOURS {
        text id PK
        text flavour_key UK
        text abi "JSON array"
        text config_schema "JSON Schema"
        int schema_version
    }
    FLAVOUR_EVENT_TYPES {
        text flavour_id PK, FK
        text event_type PK
        text category
        text topic0 "routes logs to type"
        text data_schema "JSON Schema"
    }
    FLAVOUR_ENTITY_TYPES {
        text flavour_id PK, FK
        text entity_type PK
        text state_schema "JSON Schema"
    }
    CONTRACTS {
        text id PK
        text issuer_id FK
        text flavour_id FK
        text evm_network UK
        text evm_contract_address UK
        text config "JSON object"
        int config_schema_version
    }
    CONTRACT_EVENTS {
        integer id PK "AUTOINCREMENT"
        text contract_id FK
        text flavour_id FK
        text event_type FK
        text tx_hash UK
        int log_index UK
        bigint block_number
        text data "JSON object"
    }
    CONTRACT_ENTITIES {
        text contract_id PK, FK
        text entity_type PK, FK
        text entity_key PK
        text flavour_id FK
        text state "JSON object"
        integer last_event_id FK
    }
    EVENT_INGESTION_CURSORS {
        text contract_id PK, FK
        text indexer_name PK
        bigint last_block_number
        text last_block_hash
    }
    TOKENS {
        text id PK
        text evm_network UK
        text smart_contract UK
        text symbol
        int decimals
    }
    AUDIT_LOGS {
        integer id PK
        text action "CREATE / UPDATE / DELETE"
        text table_name
        text record_pk "JSON object"
        text old_data "JSON object"
        text new_data "JSON object"
        text changed_by
    }
```

**Reading the diagram**

| Group | Tables | Role |
|---|---|---|
| Registry | `blockchain_glint_flavours`, `blockchain_flavour_event_types`, `blockchain_flavour_entity_types` | Flavours, their events and derived-state types, with JSON Schemas |
| Platform | `issuers`, `blockchain_contracts`, `blockchain_tokens` | Who deploys what, and where |
| Chain data | `blockchain_contract_events`, `blockchain_contract_entities`, `blockchain_event_ingestion_cursors` | Decoded logs, derived state, indexer progress |
| Audit | `audit_logs` | Written by triggers; no foreign keys by design |

Notes:

- `contract_events` and `contract_entities` also reference `contracts (id, flavour_id)` as a composite key, so a row's flavour always matches its contract's flavour.
- `tokens` is a standalone reference table with no foreign keys.
- `audit_logs` records `table_name` and `record_pk` as data, so it can audit any table.

---

## 3. Shared infrastructure

### 3.1 Foreign keys and types

- `PRAGMA foreign_keys = ON` is part of the schema script; it must be enabled on every connection. `store.New` uses a single connection, which also makes writes and transaction state predictable.
- There are no PostgreSQL domains. Addresses/hashes are lowercase TEXT; UUIDs are generated in Go (`google/uuid`) because SQLite cannot call functions in a column default.
- JSON payload columns carry `json_type(...) = 'object'/'array'` CHECK constraints. Full JSON Schema validation happens in the application.

### 3.2 `audit_logs` (audit trail)

One row per `INSERT`, `UPDATE` or `DELETE` on an audited table.

| Column | Role |
|---|---|
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` |
| `action` | `CREATE`, `UPDATE` or `DELETE` |
| `table_name` | Name of the affected table |
| `record_pk` | JSON object of the affected row's primary-key columns (supports composite keys) |
| `old_data` / `new_data` | Row snapshots before and after the change |
| `changed_by` | Actor, read from `app_context.current_user` |
| `logged_at` | `strftime('%Y-%m-%dT%H:%M:%fZ','now')` |

A `CHECK` constraint (`logs_payload_matches_action`) enforces the payload shape: `CREATE` has only `new_data`, `DELETE` has only `old_data`, `UPDATE` has both. Indexes cover lookups by table/time and by action.

Set the actor inside a transaction with the `SetActor` query (exposed as `store.SetActor`):

```go
err := store.WithTx(ctx, func(tx *store.Store) error {
    return tx.SetActor(ctx, "issuer-id-or-service")
})
```

Because the actor row lives in the same SQLite database, setting it inside a transaction is rolled back with the transaction.

### 3.3 Audit triggers

SQLite has no `plpgsql` or `to_jsonb()`. Each audited table therefore has three explicit triggers (`_insert`, `_update`, `_delete`) that build their JSON payloads with `json_object()` and `json()`. Update triggers compare mutable columns in the `WHEN` clause (`OLD.col IS NOT NEW.col`) to skip no-op updates. `issuers.password_hash` is never included in the payload.

---

## 4. Tables

### 4.1 Registry tables (the dynamic core)

#### `blockchain_glint_flavours`
The root of the registry. One row per supported contract type.

| Column | Purpose |
|---|---|
| `id` | UUID primary key (generated by the application) |
| `flavour_key` | Unique machine key |
| `display_name` | Unique human-readable name |
| `description` | Free text |
| `abi` | Full contract ABI (JSON array), used to decode logs |
| `config_schema` | JSON Schema for `contracts.config` |
| `schema_version` | Version counter for the flavour definition (> 0) |
| `is_active` | Soft switch to disable a flavour without deleting it |

`config_schema` must be a JSON object. Audited.

#### `blockchain_flavour_event_types`
Every event a flavour can emit. Composite PK `(flavour_id, event_type)`.

| Column | Purpose |
|---|---|
| `event_type` | Flavour-defined event name |
| `category` | Free-form grouping |
| `topic0` | `keccak256` of the event signature, used to route a raw log to its event type |
| `abi_fragment` | ABI entry for this event |
| `data_schema` | JSON Schema for `contract_events.data` |
| `schema_version`, `is_active` | Versioning and soft-disable |

A partial unique index on `(flavour_id, topic0)` (where `topic0 IS NOT NULL`) allows one event type per signature within a flavour. Cascades on flavour deletion. Audited.

#### `blockchain_flavour_entity_types`
Derived state objects maintained from events. Composite PK `(flavour_id, entity_type)`.

| Column | Purpose |
|---|---|
| `entity_type` | Flavour-defined name of the object type |
| `description` | What the object represents |
| `state_schema` | JSON Schema for `contract_entities.state` |
| `schema_version`, `is_active` | Versioning and soft-disable |

Audited.

### 4.2 Platform tables

#### `issuers`
Accounts that deploy and own contracts.

| Column | Purpose |
|---|---|
| `id` | UUID primary key |
| `display_name` | Optional unique public name |
| `email` | Login identifier, unique case-insensitively via `LOWER(email)` |
| `password_hash` | Credential hash, excluded from audit payloads |
| `organization_name`, `description`, `website` | Profile information |

#### `blockchain_tokens`
Optional generic ERC-20 reference data, scoped per network. Unique on `(evm_network, smart_contract)`; `decimals` is checked to be 0–77; partial index for active rows. Audited.

### 4.3 Deployment table

#### `blockchain_contracts`
One row per deployed contract instance: deployment metadata in typed columns, flavour-specific parameters in a JSON `config` column.

| Column | Purpose |
|---|---|
| `issuer_id` | Owner (`ON DELETE RESTRICT`) |
| `flavour_id` | The flavour this contract is an instance of (`ON DELETE RESTRICT`) |
| `name` | Display name |
| `evm_network`, `evm_contract_address` | Where it lives; unique together |
| `deployment_tx_hash`, `deployed_block` | Provenance and indexer start point |
| `config` | Flavour-specific configuration, validated against `config_schema` |
| `config_schema_version` | Flavour schema version used to validate `config` |

`unique_contract_id_flavour (id, flavour_id)` allows child tables to reference both columns, guaranteeing a child row's flavour matches its contract's flavour. Audited.

### 4.4 Chain data tables

#### `blockchain_contract_events`
One row per on-chain log, raw and decoded together: the append-only record of what happened on chain.

| Column | Purpose |
|---|---|
| `id` | `INTEGER PRIMARY KEY AUTOINCREMENT` |
| `contract_id`, `flavour_id` | Owning contract (composite FK, cascades on delete) |
| `event_type` | Must exist in `flavour_event_types` for this flavour (composite FK, `RESTRICT`) |
| `schema_version` | Version of `data_schema` used for this row |
| `tx_hash`, `log_index` | Log identity; unique with `contract_id`, making ingestion idempotent |
| `block_number`, `block_hash`, `block_timestamp` | Chain position and chain time. `block_timestamp` is RFC3339Nano TEXT; `''` means unknown |
| `emitter` | Address that emitted the log |
| `topics` | Raw topics (JSON array) |
| `data` | Decoded payload (JSON object) |

Indexes cover access by contract/block, contract/type, flavour/type, tx hash and timestamp. **Not audited**: it is append-only chain data with its own timestamps.

#### `blockchain_contract_entities`
Generic derived state: one row per object, keyed by `(contract_id, entity_type, entity_key)`.

| Column | Purpose |
|---|---|
| `entity_type` | Must exist in `flavour_entity_types` for this flavour (composite FK, `RESTRICT`) |
| `entity_key` | Flavour-defined identifier of the object |
| `state` | Current state (JSON object) |
| `schema_version` | Version of `state_schema` used |
| `last_event_id` | Event that last changed this entity (`ON DELETE SET NULL`) |
| `last_block` | Block of the last change |

Indexed by `(flavour_id, entity_type)`. **Not audited**: high-churn and rebuildable by replaying `contract_events`.

#### `blockchain_event_ingestion_cursors`
Indexer progress, one row per `(contract_id, indexer_name)`.

| Column | Purpose |
|---|---|
| `indexer_name` | Allows several independent indexers (live, backfill) per contract |
| `last_block_number` | Last block processed (>= 0) |
| `last_block_hash` | Hash of that block, useful for reorg detection |

**Not audited**, because it is written constantly.

### 4.5 `contract_events` vs `contract_entities`

**Events record what happened. Entities record what is true now.**

| Aspect | `blockchain_contract_events` | `blockchain_contract_entities` |
|---|---|---|
| Question answered | "What happened, and when?" | "What is the current state of object X?" |
| Nature | Immutable history, one row per log | Mutable current state, one row per object |
| Write pattern | Append-only, never updated | Updated in place as events arrive |
| Row identity | `(contract_id, tx_hash, log_index)` | `(contract_id, entity_type, entity_key)` |
| Validated by | event type's `data_schema` | entity type's `state_schema` |
| Source of truth? | **Yes** | **No**, it is derived |
| Rebuildable? | Only by re-reading the chain | Yes, by replaying events |
| Audited? | No | No |
| Traceability | `block_number`, `block_hash`, `block_timestamp` | `last_event_id`, `last_block` |

Each event is stored once. If it affects an object, the program updates that object's entity row and records which event did so. If entities are ever wrong, the table can be truncated and rebuilt by replaying events in `(block_number, log_index)` order.

---

## 5. A dynamic schema system

Adding a new contract type, event or derived-state object requires **no DDL** — only rows in the registry.

### 5.1 A registry that describes the data

| Registry column | Validates |
|---|---|
| `blockchain_glint_flavours.config_schema` | `blockchain_contracts.config` |
| `blockchain_flavour_event_types.data_schema` | `blockchain_contract_events.data` |
| `blockchain_flavour_entity_types.state_schema` | `blockchain_contract_entities.state` |

Each holds a JSON Schema document, so the registry is a machine-readable data dictionary inside the database.

### 5.2 Generic storage tables with JSON payloads

`contracts`, `contract_events` and `contract_entities` have fixed typed columns for universal data (identity, chain position, ownership) and one JSON TEXT column for flavour-specific data (`config`, `data`, `state`). New flavours reuse the same physical tables.

### 5.3 Referential integrity tied to the registry

- `contract_events (flavour_id, event_type)` must exist in `flavour_event_types`.
- `contract_entities (flavour_id, entity_type)` must exist in `flavour_entity_types`.
- Both reference `contracts (id, flavour_id)`, so a row's `flavour_id` must equal its contract's `flavour_id`.
- Registry rows are protected with `ON DELETE RESTRICT` where instance data depends on them.

### 5.4 Versioning

Registry rows carry `schema_version`; instance rows record the version they were validated against. `is_active` flags retire definitions without deleting history.

### 5.5 Runtime flow

1. **Register a flavour.** `store.SeedFlavour` upserts ABI and `config_schema`, then event and entity types.
2. **Deploy a contract.** Insert into `blockchain_contracts` after validating `config`.
3. **Ingest logs.** Match each log's `topic0` to an `event_type`, decode, validate and insert into `blockchain_contract_events`. The unique `(contract_id, tx_hash, log_index)` key makes re-ingestion safe; cursors record progress.
4. **Derive state.** Apply events to upsert `blockchain_contract_entities`, recording `last_event_id` and `last_block`.
5. **Audit.** Triggers write registry/issuer/token/contract changes to `audit_logs`.

### 5.6 Illustrative example

```sql
INSERT INTO blockchain_glint_flavours
    (id, flavour_key, display_name, abi, config_schema)
VALUES ('33333333-3333-4333-8333-333333333333', 'example_vault', 'Example Vault', '[]',
        '{"type":"object","required":["asset"],"properties":{"asset":{"type":"string"}}}');

INSERT INTO blockchain_flavour_event_types
    (flavour_id, event_type, category, topic0, data_schema)
SELECT id, 'Deposited', 'funds', '0x<keccak256 of the signature>',
       '{"type":"object","required":["user","amount"]}'
FROM blockchain_glint_flavours WHERE flavour_key = 'example_vault';

INSERT INTO blockchain_flavour_entity_types (flavour_id, entity_type, state_schema)
SELECT id, 'position', '{"type":"object","required":["balance"]}'
FROM blockchain_glint_flavours WHERE flavour_key = 'example_vault';
```

After this, the indexer can ingest `Deposited` events and maintain `position` entities for any contract of that flavour with no schema change.

---

## 6. Design decisions and trade-offs

| Decision | Rationale | Trade-off |
|---|---|---|
| SQLite instead of PostgreSQL | Zero-service, embedded database; pure-Go driver (`modernc.org/sqlite`) keeps builds simple | Single-writer; not suited to multi-node deployments |
| JSON Schema validated in the application | SQLite has no native JSON Schema validation; schemas stay dynamic data | Database enforces only object/array shape via `json_type` |
| Audit via explicit triggers instead of timestamp columns | One consistent history mechanism with before/after snapshots and actor | No "last modified" column; no-op-update suppression enumerates columns per table |
| `contract_events` / `contract_entities` not audited | Events are append-only with chain timestamps; entities are high-churn and rebuildable | Manual edits to these tables are not tracked |
| Composite keys for flavour consistency | The database prevents cross-flavour data | Wider keys and foreign keys |
| UUIDs generated in Go | SQLite cannot call `random()` in a DEFAULT clause | Writers must supply an id |
| Lowercase address/hash convention | Consistent matching, no case-related duplicates | Writers must normalise before insert |

---

## 7. Operational notes

- `store.New(ctx, dsn)` applies the schema on startup; the DSN is any SQLite filename/URI accepted by `modernc.org/sqlite` (for example `file:glint.db`).
- Set the actor inside a transaction with `tx.SetActor` so audit rows carry `changed_by`.
- Deleting a contract cascades to its events, entities and cursors.
- Event/entity types cannot be deleted while events/entities use them (`RESTRICT`). Set `is_active = 0` to retire them instead.
- When schemas change, bump `schema_version` and keep the old semantics available so historical rows remain readable.
- `last_block_hash` in the cursor table can be compared against the chain to detect reorgs, after which affected events and entities can be rolled back and replayed.
- Regenerate query code after editing any file in `internal/db/queries`: `sqlc generate`.
