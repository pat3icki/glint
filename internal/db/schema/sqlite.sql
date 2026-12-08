-- ============================================================
-- GLINT ECOSYSTEM — DYNAMIC SQLITE SCHEMA (v5)
--
-- SQLite port of the former PostgreSQL v4 schema. Former schemas are
-- represented by table-name prefixes:
--   blockchain_* : indexed contract state and flavour registry
--   issuers      : platform users (formerly public)
--
-- JSON documents are stored as TEXT and validated with the SQLite JSON1
-- functions. The application still validates payloads against the JSON
-- Schemas kept in the registry.
--
-- Idempotent: safe to execute on every startup.
-- Addresses/hashes are stored as lowercase 0x-prefixed hex TEXT.
-- ============================================================

PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;

-- ============================================================
-- GLINT FLAVOURS (the registry root)
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain_glint_flavours (
    id             TEXT PRIMARY KEY,
    flavour_key    TEXT NOT NULL UNIQUE,
    display_name   TEXT NOT NULL UNIQUE,
    description    TEXT,
    abi            TEXT NOT NULL DEFAULT '[]',
    config_schema  TEXT NOT NULL DEFAULT '{}',
    schema_version INTEGER NOT NULL DEFAULT 1 CHECK (schema_version > 0),
    is_active      INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    CONSTRAINT flavours_config_schema_is_object CHECK (json_type(config_schema) = 'object')
);

-- ============================================================
-- FLAVOUR EVENT TYPES
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain_flavour_event_types (
    flavour_id     TEXT NOT NULL REFERENCES blockchain_glint_flavours(id) ON DELETE CASCADE,
    event_type     TEXT NOT NULL,
    category       TEXT NOT NULL,
    topic0         TEXT,
    abi_fragment   TEXT,
    data_schema    TEXT NOT NULL DEFAULT '{}',
    schema_version INTEGER NOT NULL DEFAULT 1 CHECK (schema_version > 0),
    is_active      INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    PRIMARY KEY (flavour_id, event_type),
    CONSTRAINT event_types_data_schema_is_object CHECK (json_type(data_schema) = 'object')
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_flavour_event_types_topic0
    ON blockchain_flavour_event_types (flavour_id, topic0) WHERE topic0 IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_flavour_event_types_category
    ON blockchain_flavour_event_types (flavour_id, category);

-- ============================================================
-- FLAVOUR ENTITY TYPES
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain_flavour_entity_types (
    flavour_id     TEXT NOT NULL REFERENCES blockchain_glint_flavours(id) ON DELETE CASCADE,
    entity_type    TEXT NOT NULL,
    description    TEXT,
    state_schema   TEXT NOT NULL DEFAULT '{}',
    schema_version INTEGER NOT NULL DEFAULT 1 CHECK (schema_version > 0),
    is_active      INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    PRIMARY KEY (flavour_id, entity_type),
    CONSTRAINT entity_types_state_schema_is_object CHECK (json_type(state_schema) = 'object')
);

-- ============================================================
-- ISSUERS
-- ============================================================
CREATE TABLE IF NOT EXISTS issuers (
    id                TEXT PRIMARY KEY,
    display_name      TEXT UNIQUE,
    email             TEXT NOT NULL,
    password_hash     TEXT NOT NULL,
    organization_name TEXT NOT NULL,
    description       TEXT,
    website           TEXT
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_issuers_email_lower ON issuers (LOWER(email));

-- ============================================================
-- TOKENS
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain_tokens (
    id             TEXT PRIMARY KEY,
    evm_network    TEXT NOT NULL,
    smart_contract TEXT NOT NULL,
    symbol         TEXT NOT NULL,
    decimals       INTEGER NOT NULL CHECK (decimals >= 0 AND decimals <= 77),
    is_active      INTEGER NOT NULL DEFAULT 1 CHECK (is_active IN (0, 1)),
    CONSTRAINT unique_token_network_address UNIQUE (evm_network, smart_contract)
);

CREATE INDEX IF NOT EXISTS idx_tokens_is_active ON blockchain_tokens (is_active) WHERE is_active = 1;

-- ============================================================
-- CONTRACTS
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain_contracts (
    id                    TEXT PRIMARY KEY,
    issuer_id             TEXT NOT NULL REFERENCES issuers(id) ON DELETE RESTRICT,
    flavour_id            TEXT NOT NULL REFERENCES blockchain_glint_flavours(id) ON DELETE RESTRICT,
    name                  TEXT NOT NULL,
    evm_network           TEXT NOT NULL,
    evm_contract_address  TEXT NOT NULL,
    deployment_tx_hash    TEXT NOT NULL DEFAULT '',
    deployed_block        INTEGER,
    config                TEXT NOT NULL DEFAULT '{}',
    config_schema_version INTEGER,
    CONSTRAINT unique_contract_network_address UNIQUE (evm_network, evm_contract_address),
    CONSTRAINT unique_contract_id_flavour UNIQUE (id, flavour_id),
    CONSTRAINT contracts_config_is_object CHECK (json_type(config) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_contracts_issuer_id  ON blockchain_contracts (issuer_id);
CREATE INDEX IF NOT EXISTS idx_contracts_flavour_id ON blockchain_contracts (flavour_id);

-- ============================================================
-- CONTRACT EVENTS (raw + decoded, one row per log, append-only)
-- block_timestamp stores RFC3339Nano text; '' means unknown.
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain_contract_events (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    contract_id     TEXT NOT NULL,
    flavour_id      TEXT NOT NULL,
    event_type      TEXT NOT NULL,
    schema_version  INTEGER NOT NULL DEFAULT 1,
    tx_hash         TEXT NOT NULL,
    log_index       INTEGER NOT NULL CHECK (log_index >= 0),
    block_number    INTEGER NOT NULL,
    block_hash      TEXT NOT NULL DEFAULT '',
    block_timestamp TEXT NOT NULL DEFAULT '',
    emitter         TEXT NOT NULL,
    topics          TEXT NOT NULL DEFAULT '[]',
    data            TEXT NOT NULL DEFAULT '{}',
    FOREIGN KEY (contract_id, flavour_id)
        REFERENCES blockchain_contracts (id, flavour_id) ON DELETE CASCADE,
    FOREIGN KEY (flavour_id, event_type)
        REFERENCES blockchain_flavour_event_types (flavour_id, event_type) ON DELETE RESTRICT,
    CONSTRAINT unique_event_log UNIQUE (contract_id, tx_hash, log_index),
    CONSTRAINT contract_events_topics_is_array CHECK (json_type(topics) = 'array'),
    CONSTRAINT contract_events_data_is_object  CHECK (json_type(data) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_contract_events_contract_block
    ON blockchain_contract_events (contract_id, block_number, log_index);
CREATE INDEX IF NOT EXISTS idx_contract_events_contract_type_block
    ON blockchain_contract_events (contract_id, event_type, block_number DESC);
CREATE INDEX IF NOT EXISTS idx_contract_events_flavour_type
    ON blockchain_contract_events (flavour_id, event_type);
CREATE INDEX IF NOT EXISTS idx_contract_events_tx
    ON blockchain_contract_events (tx_hash);
CREATE INDEX IF NOT EXISTS idx_contract_events_timestamp
    ON blockchain_contract_events (block_timestamp);

-- ============================================================
-- CONTRACT ENTITIES (derived state, rebuilt by replaying events)
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain_contract_entities (
    contract_id    TEXT NOT NULL,
    flavour_id     TEXT NOT NULL,
    entity_type    TEXT NOT NULL,
    entity_key     TEXT NOT NULL,
    state          TEXT NOT NULL DEFAULT '{}',
    schema_version INTEGER NOT NULL DEFAULT 1,
    last_event_id  INTEGER REFERENCES blockchain_contract_events(id) ON DELETE SET NULL,
    last_block     INTEGER,
    PRIMARY KEY (contract_id, entity_type, entity_key),
    FOREIGN KEY (contract_id, flavour_id)
        REFERENCES blockchain_contracts (id, flavour_id) ON DELETE CASCADE,
    FOREIGN KEY (flavour_id, entity_type)
        REFERENCES blockchain_flavour_entity_types (flavour_id, entity_type) ON DELETE RESTRICT,
    CONSTRAINT contract_entities_state_is_object CHECK (json_type(state) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_contract_entities_flavour_type
    ON blockchain_contract_entities (flavour_id, entity_type);

-- ============================================================
-- INGESTION CURSOR
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain_event_ingestion_cursors (
    contract_id       TEXT NOT NULL REFERENCES blockchain_contracts(id) ON DELETE CASCADE,
    indexer_name      TEXT NOT NULL,
    last_block_number INTEGER NOT NULL DEFAULT 0 CHECK (last_block_number >= 0),
    last_block_hash   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (contract_id, indexer_name)
);

