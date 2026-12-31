-- ============================================================
-- GLINT ECOSYSTEM — DYNAMIC POSTGRESQL SCHEMA
--
-- Flavour-agnostic: glint_flavours is the registry that drives everything:
--   * flavour_event_types    : events a flavour emits + JSON Schema for decoded data
--   * flavour_entity_types   : derived state objects + JSON Schema for state
--   * flavour_abi_schemas    : generated ABI JSON Schemas (event/function/error)
--   * glint_flavours.config_schema : JSON Schema for contracts.config
--
-- Initial schema migration, applied by golang-migrate via storage.New.
-- Statements use IF NOT EXISTS / guarded domains so the DDL is also rerunnable.
-- Addresses/hashes are stored as lowercase 0x-prefixed hex.
-- ============================================================

CREATE SCHEMA IF NOT EXISTS blockchain;
CREATE SCHEMA IF NOT EXISTS public;

-- ============================================================
-- DOMAINS
-- ============================================================
DO $$ BEGIN
    CREATE DOMAIN blockchain.evm_address AS VARCHAR(42)
        CHECK (VALUE ~ '^0x[0-9a-f]{40}$');
EXCEPTION WHEN duplicate_object THEN NULL; END $$;

DO $$ BEGIN
    CREATE DOMAIN blockchain.evm_hash32 AS VARCHAR(66)
        CHECK (VALUE ~ '^0x[0-9a-f]{64}$');
EXCEPTION WHEN duplicate_object THEN NULL; END $$;

-- ============================================================
-- GLINT FLAVOURS (the registry root)
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain.glint_flavours (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    flavour_name   VARCHAR(50)  UNIQUE NOT NULL,
    display_name   VARCHAR(100) UNIQUE NOT NULL,
    description    TEXT,
    abi            JSONB NOT NULL DEFAULT '[]'::JSONB,
    config_schema  JSONB NOT NULL DEFAULT '{}'::JSONB,
    schema_version INTEGER NOT NULL DEFAULT 1 CHECK (schema_version > 0),
    is_active      BOOLEAN NOT NULL DEFAULT TRUE,
    CONSTRAINT flavours_config_schema_is_object CHECK (jsonb_typeof(config_schema) = 'object')
);

-- ============================================================
-- FLAVOUR EVENT TYPES
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain.flavour_event_types (
    flavour_id     UUID NOT NULL REFERENCES blockchain.glint_flavours(id) ON DELETE CASCADE,
    event_type     VARCHAR(100) NOT NULL,
    category       VARCHAR(60)  NOT NULL,
    topic0         blockchain.evm_hash32,
    abi_fragment   JSONB,
    data_schema    JSONB NOT NULL DEFAULT '{}'::JSONB,
    schema_version INTEGER NOT NULL DEFAULT 1 CHECK (schema_version > 0),
    is_active      BOOLEAN NOT NULL DEFAULT TRUE,
    PRIMARY KEY (flavour_id, event_type),
    CONSTRAINT event_types_data_schema_is_object CHECK (jsonb_typeof(data_schema) = 'object')
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_flavour_event_types_topic0
    ON blockchain.flavour_event_types (flavour_id, topic0) WHERE topic0 IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_flavour_event_types_category
    ON blockchain.flavour_event_types (flavour_id, category);

-- ============================================================
-- FLAVOUR ENTITY TYPES
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain.flavour_entity_types (
    flavour_id     UUID NOT NULL REFERENCES blockchain.glint_flavours(id) ON DELETE CASCADE,
    entity_type    VARCHAR(100) NOT NULL,
    description    TEXT,
    state_schema   JSONB NOT NULL DEFAULT '{}'::JSONB,
    schema_version INTEGER NOT NULL DEFAULT 1 CHECK (schema_version > 0),
    is_active      BOOLEAN NOT NULL DEFAULT TRUE,
    PRIMARY KEY (flavour_id, entity_type),
    CONSTRAINT entity_types_state_schema_is_object CHECK (jsonb_typeof(state_schema) = 'object')
);

-- ============================================================
-- FLAVOUR ABI SCHEMAS
-- Generated JSON Schema documents from pkg/abischema, keyed by
-- flavour name, schema kind (event/function/error) and ABI name.
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain.flavour_abi_schemas (
    flavour TEXT NOT NULL
        REFERENCES blockchain.glint_flavours(flavour_name) ON DELETE CASCADE,
    type    TEXT NOT NULL CHECK (type IN ('event', 'function', 'error')),
    name    TEXT NOT NULL,
    data    JSONB NOT NULL,
    PRIMARY KEY (flavour, type, name),
    CONSTRAINT flavour_abi_schemas_data_is_object CHECK (jsonb_typeof(data) = 'object')
);

-- ============================================================
-- ISSUERS
-- ============================================================
CREATE TABLE IF NOT EXISTS issuers (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    display_name      VARCHAR(255) UNIQUE,
    email             VARCHAR(255) NOT NULL,
    password_hash     TEXT NOT NULL,
    organization_name VARCHAR(255) NOT NULL,
    description       TEXT,
    website           VARCHAR(255)
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_issuers_email_lower ON issuers (LOWER(email));

-- ============================================================
-- TOKENS
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain.tokens (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    evm_network    VARCHAR(255) NOT NULL,
    smart_contract blockchain.evm_address NOT NULL,
    symbol         VARCHAR(255) NOT NULL,
    decimals       INTEGER NOT NULL CHECK (decimals >= 0 AND decimals <= 77),
    is_active      BOOLEAN NOT NULL DEFAULT TRUE,
    CONSTRAINT unique_token_network_address UNIQUE (evm_network, smart_contract)
);

CREATE INDEX IF NOT EXISTS idx_tokens_is_active
    ON blockchain.tokens (is_active) WHERE is_active = TRUE;

-- ============================================================
-- CONTRACTS
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain.contracts (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    issuer_id             UUID NOT NULL REFERENCES issuers(id) ON DELETE RESTRICT,
    flavour_id            UUID NOT NULL REFERENCES blockchain.glint_flavours(id) ON DELETE RESTRICT,
    name                  VARCHAR(255) NOT NULL,
    evm_network           VARCHAR(255) NOT NULL,
    evm_contract_address  blockchain.evm_address NOT NULL,
    deployment_tx_hash    blockchain.evm_hash32,
    deployed_block        BIGINT,
    config                JSONB NOT NULL DEFAULT '{}'::JSONB,
    config_schema_version INTEGER,
    CONSTRAINT unique_contract_network_address UNIQUE (evm_network, evm_contract_address),
    CONSTRAINT unique_contract_id_flavour UNIQUE (id, flavour_id),
    CONSTRAINT contracts_config_is_object CHECK (jsonb_typeof(config) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_contracts_issuer_id  ON blockchain.contracts (issuer_id);
CREATE INDEX IF NOT EXISTS idx_contracts_flavour_id ON blockchain.contracts (flavour_id);

-- ============================================================
-- CONTRACT EVENTS (raw + decoded, one row per log, append-only)
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain.contract_events (
    id              BIGSERIAL PRIMARY KEY,
    contract_id     UUID NOT NULL,
    flavour_id      UUID NOT NULL,
    event_type      VARCHAR(100) NOT NULL,
    schema_version  INTEGER NOT NULL DEFAULT 1,
    tx_hash         blockchain.evm_hash32 NOT NULL,
    log_index       INTEGER NOT NULL CHECK (log_index >= 0),
    block_number    BIGINT NOT NULL,
    block_hash      blockchain.evm_hash32,
    block_timestamp TIMESTAMPTZ,
    emitter         blockchain.evm_address NOT NULL,
    topics          JSONB NOT NULL DEFAULT '[]'::JSONB,
    data            JSONB NOT NULL DEFAULT '{}'::JSONB,
    FOREIGN KEY (contract_id, flavour_id)
        REFERENCES blockchain.contracts (id, flavour_id) ON DELETE CASCADE,
    FOREIGN KEY (flavour_id, event_type)
        REFERENCES blockchain.flavour_event_types (flavour_id, event_type) ON DELETE RESTRICT,
    CONSTRAINT unique_event_log UNIQUE (contract_id, tx_hash, log_index),
    CONSTRAINT contract_events_topics_is_array CHECK (jsonb_typeof(topics) = 'array'),
    CONSTRAINT contract_events_data_is_object  CHECK (jsonb_typeof(data) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_contract_events_contract_block
    ON blockchain.contract_events (contract_id, block_number, log_index);
CREATE INDEX IF NOT EXISTS idx_contract_events_contract_type_block
    ON blockchain.contract_events (contract_id, event_type, block_number DESC);
CREATE INDEX IF NOT EXISTS idx_contract_events_flavour_type
    ON blockchain.contract_events (flavour_id, event_type);
CREATE INDEX IF NOT EXISTS idx_contract_events_tx
    ON blockchain.contract_events (tx_hash);
CREATE INDEX IF NOT EXISTS idx_contract_events_timestamp
    ON blockchain.contract_events (block_timestamp);
CREATE INDEX IF NOT EXISTS idx_contract_events_data_gin
    ON blockchain.contract_events USING GIN (data jsonb_path_ops);

-- ============================================================
-- CONTRACT ENTITIES (derived state, rebuilt by replaying events)
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain.contract_entities (
    contract_id    UUID NOT NULL,
    flavour_id     UUID NOT NULL,
    entity_type    VARCHAR(100) NOT NULL,
    entity_key     VARCHAR(255) NOT NULL,
    state          JSONB NOT NULL DEFAULT '{}'::JSONB,
    schema_version INTEGER NOT NULL DEFAULT 1,
    last_event_id  BIGINT REFERENCES blockchain.contract_events(id) ON DELETE SET NULL,
    last_block     BIGINT,
    PRIMARY KEY (contract_id, entity_type, entity_key),
    FOREIGN KEY (contract_id, flavour_id)
        REFERENCES blockchain.contracts (id, flavour_id) ON DELETE CASCADE,
    FOREIGN KEY (flavour_id, entity_type)
        REFERENCES blockchain.flavour_entity_types (flavour_id, entity_type) ON DELETE RESTRICT,
    CONSTRAINT contract_entities_state_is_object CHECK (jsonb_typeof(state) = 'object')
);

CREATE INDEX IF NOT EXISTS idx_contract_entities_flavour_type
    ON blockchain.contract_entities (flavour_id, entity_type);
CREATE INDEX IF NOT EXISTS idx_contract_entities_state_gin
    ON blockchain.contract_entities USING GIN (state jsonb_path_ops);

-- ============================================================
-- INGESTION CURSOR
-- ============================================================
CREATE TABLE IF NOT EXISTS blockchain.event_ingestion_cursors (
    contract_id       UUID NOT NULL REFERENCES blockchain.contracts(id) ON DELETE CASCADE,
    indexer_name      VARCHAR(100) NOT NULL,
    last_block_number BIGINT NOT NULL DEFAULT 0 CHECK (last_block_number >= 0),
    last_block_hash   blockchain.evm_hash32,
    PRIMARY KEY (contract_id, indexer_name)
);
