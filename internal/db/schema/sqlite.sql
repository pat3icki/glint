-- ============================================================
-- GLINT ECOSYSTEM — DYNAMIC SQLITE SCHEMA (v5)
--
-- SQLite port of the former PostgreSQL v4 schema. PostgreSQL schemas
-- (blockchain / schema_logs / public) are represented by table-name prefixes:
--   blockchain_* : indexed contract state and flavour registry
--   audit_logs   : former schema_logs.logs
--   app_context  : transaction-scoped actor used by the audit triggers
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
-- APP CONTEXT (actor for the audit triggers)
-- Set inside a transaction with queries.SetActor so that rollback
-- also discards the actor change.
-- ============================================================
CREATE TABLE IF NOT EXISTS app_context (
    id           INTEGER PRIMARY KEY CHECK (id = 1),
    current_user TEXT NOT NULL DEFAULT ''
);

INSERT OR IGNORE INTO app_context (id, current_user) VALUES (1, '');

-- ============================================================
-- AUDIT LOG
-- One row per INSERT / UPDATE / DELETE on an audited table.
--   CREATE : old_data NULL,     new_data = row
--   UPDATE : old_data = before, new_data = after
--   DELETE : old_data = row,    new_data NULL
-- ============================================================
CREATE TABLE IF NOT EXISTS audit_logs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    action      TEXT NOT NULL CHECK (action IN ('CREATE', 'UPDATE', 'DELETE')),
    table_name  TEXT NOT NULL,
    record_pk   TEXT NOT NULL CHECK (json_type(record_pk) = 'object'),
    old_data    TEXT CHECK (json_type(old_data) = 'object'),
    new_data    TEXT CHECK (json_type(new_data) = 'object'),
    changed_by  TEXT,
    logged_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    CONSTRAINT logs_payload_matches_action CHECK (
        (action = 'CREATE' AND old_data IS NULL     AND new_data IS NOT NULL) OR
        (action = 'UPDATE' AND old_data IS NOT NULL AND new_data IS NOT NULL) OR
        (action = 'DELETE' AND old_data IS NOT NULL AND new_data IS NULL)
    )
);

CREATE INDEX IF NOT EXISTS idx_logs_table_time ON audit_logs (table_name, logged_at DESC);
CREATE INDEX IF NOT EXISTS idx_logs_action     ON audit_logs (action);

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
-- password_hash is excluded from the audit payloads.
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

-- ============================================================
-- AUDIT TRIGGERS
-- SQLite has no plpgsql/to_jsonb, so each trigger builds its JSON payload
-- explicitly with json_object() / json(). OLD IS NOT NEW is not valid in a
-- SQLite WHEN clause; compare all mutable columns instead.
-- ============================================================

-- glint_flavours -------------------------------------------------
CREATE TRIGGER IF NOT EXISTS log_glint_flavours_insert
AFTER INSERT ON blockchain_glint_flavours FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('CREATE', 'blockchain_glint_flavours', json_object('id', NEW.id), NULL,
            json_object('id', NEW.id, 'flavour_key', NEW.flavour_key,
                        'display_name', NEW.display_name, 'description', NEW.description,
                        'abi', json(NEW.abi), 'config_schema', json(NEW.config_schema),
                        'schema_version', NEW.schema_version, 'is_active', NEW.is_active),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_glint_flavours_update
AFTER UPDATE ON blockchain_glint_flavours FOR EACH ROW
WHEN OLD.flavour_key IS NOT NEW.flavour_key
  OR OLD.display_name IS NOT NEW.display_name
  OR OLD.description IS NOT NEW.description
  OR OLD.abi IS NOT NEW.abi
  OR OLD.config_schema IS NOT NEW.config_schema
  OR OLD.schema_version IS NOT NEW.schema_version
  OR OLD.is_active IS NOT NEW.is_active
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('UPDATE', 'blockchain_glint_flavours', json_object('id', NEW.id),
            json_object('id', OLD.id, 'flavour_key', OLD.flavour_key,
                        'display_name', OLD.display_name, 'description', OLD.description,
                        'abi', json(OLD.abi), 'config_schema', json(OLD.config_schema),
                        'schema_version', OLD.schema_version, 'is_active', OLD.is_active),
            json_object('id', NEW.id, 'flavour_key', NEW.flavour_key,
                        'display_name', NEW.display_name, 'description', NEW.description,
                        'abi', json(NEW.abi), 'config_schema', json(NEW.config_schema),
                        'schema_version', NEW.schema_version, 'is_active', NEW.is_active),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_glint_flavours_delete
AFTER DELETE ON blockchain_glint_flavours FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('DELETE', 'blockchain_glint_flavours', json_object('id', OLD.id),
            json_object('id', OLD.id, 'flavour_key', OLD.flavour_key,
                        'display_name', OLD.display_name, 'description', OLD.description,
                        'abi', json(OLD.abi), 'config_schema', json(OLD.config_schema),
                        'schema_version', OLD.schema_version, 'is_active', OLD.is_active),
            NULL, (SELECT current_user FROM app_context WHERE id = 1));
END;

-- flavour_event_types -------------------------------------------
CREATE TRIGGER IF NOT EXISTS log_flavour_event_types_insert
AFTER INSERT ON blockchain_flavour_event_types FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('CREATE', 'blockchain_flavour_event_types',
            json_object('flavour_id', NEW.flavour_id, 'event_type', NEW.event_type), NULL,
            json_object('flavour_id', NEW.flavour_id, 'event_type', NEW.event_type,
                        'category', NEW.category, 'topic0', NEW.topic0,
                        'abi_fragment', json(NEW.abi_fragment),
                        'data_schema', json(NEW.data_schema),
                        'schema_version', NEW.schema_version, 'is_active', NEW.is_active),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_flavour_event_types_update
AFTER UPDATE ON blockchain_flavour_event_types FOR EACH ROW
WHEN OLD.category IS NOT NEW.category OR OLD.topic0 IS NOT NEW.topic0
  OR OLD.abi_fragment IS NOT NEW.abi_fragment OR OLD.data_schema IS NOT NEW.data_schema
  OR OLD.schema_version IS NOT NEW.schema_version OR OLD.is_active IS NOT NEW.is_active
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('UPDATE', 'blockchain_flavour_event_types',
            json_object('flavour_id', NEW.flavour_id, 'event_type', NEW.event_type),
            json_object('flavour_id', OLD.flavour_id, 'event_type', OLD.event_type,
                        'category', OLD.category, 'topic0', OLD.topic0,
                        'abi_fragment', json(OLD.abi_fragment),
                        'data_schema', json(OLD.data_schema),
                        'schema_version', OLD.schema_version, 'is_active', OLD.is_active),
            json_object('flavour_id', NEW.flavour_id, 'event_type', NEW.event_type,
                        'category', NEW.category, 'topic0', NEW.topic0,
                        'abi_fragment', json(NEW.abi_fragment),
                        'data_schema', json(NEW.data_schema),
                        'schema_version', NEW.schema_version, 'is_active', NEW.is_active),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_flavour_event_types_delete
AFTER DELETE ON blockchain_flavour_event_types FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('DELETE', 'blockchain_flavour_event_types',
            json_object('flavour_id', OLD.flavour_id, 'event_type', OLD.event_type),
            json_object('flavour_id', OLD.flavour_id, 'event_type', OLD.event_type,
                        'category', OLD.category, 'topic0', OLD.topic0,
                        'abi_fragment', json(OLD.abi_fragment),
                        'data_schema', json(OLD.data_schema),
                        'schema_version', OLD.schema_version, 'is_active', OLD.is_active),
            NULL, (SELECT current_user FROM app_context WHERE id = 1));
END;

-- flavour_entity_types ------------------------------------------
CREATE TRIGGER IF NOT EXISTS log_flavour_entity_types_insert
AFTER INSERT ON blockchain_flavour_entity_types FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('CREATE', 'blockchain_flavour_entity_types',
            json_object('flavour_id', NEW.flavour_id, 'entity_type', NEW.entity_type), NULL,
            json_object('flavour_id', NEW.flavour_id, 'entity_type', NEW.entity_type,
                        'description', NEW.description,
                        'state_schema', json(NEW.state_schema),
                        'schema_version', NEW.schema_version, 'is_active', NEW.is_active),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_flavour_entity_types_update
AFTER UPDATE ON blockchain_flavour_entity_types FOR EACH ROW
WHEN OLD.description IS NOT NEW.description OR OLD.state_schema IS NOT NEW.state_schema
  OR OLD.schema_version IS NOT NEW.schema_version OR OLD.is_active IS NOT NEW.is_active
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('UPDATE', 'blockchain_flavour_entity_types',
            json_object('flavour_id', NEW.flavour_id, 'entity_type', NEW.entity_type),
            json_object('flavour_id', OLD.flavour_id, 'entity_type', OLD.entity_type,
                        'description', OLD.description,
                        'state_schema', json(OLD.state_schema),
                        'schema_version', OLD.schema_version, 'is_active', OLD.is_active),
            json_object('flavour_id', NEW.flavour_id, 'entity_type', NEW.entity_type,
                        'description', NEW.description,
                        'state_schema', json(NEW.state_schema),
                        'schema_version', NEW.schema_version, 'is_active', NEW.is_active),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_flavour_entity_types_delete
AFTER DELETE ON blockchain_flavour_entity_types FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('DELETE', 'blockchain_flavour_entity_types',
            json_object('flavour_id', OLD.flavour_id, 'entity_type', OLD.entity_type),
            json_object('flavour_id', OLD.flavour_id, 'entity_type', OLD.entity_type,
                        'description', OLD.description,
                        'state_schema', json(OLD.state_schema),
                        'schema_version', OLD.schema_version, 'is_active', OLD.is_active),
            NULL, (SELECT current_user FROM app_context WHERE id = 1));
END;

-- issuers -------------------------------------------------------
CREATE TRIGGER IF NOT EXISTS log_issuers_insert
AFTER INSERT ON issuers FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('CREATE', 'issuers', json_object('id', NEW.id), NULL,
            json_object('id', NEW.id, 'display_name', NEW.display_name, 'email', NEW.email,
                        'organization_name', NEW.organization_name,
                        'description', NEW.description, 'website', NEW.website),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_issuers_update
AFTER UPDATE ON issuers FOR EACH ROW
WHEN OLD.display_name IS NOT NEW.display_name OR OLD.email IS NOT NEW.email
  OR OLD.organization_name IS NOT NEW.organization_name
  OR OLD.description IS NOT NEW.description OR OLD.website IS NOT NEW.website
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('UPDATE', 'issuers', json_object('id', NEW.id),
            json_object('id', OLD.id, 'display_name', OLD.display_name, 'email', OLD.email,
                        'organization_name', OLD.organization_name,
                        'description', OLD.description, 'website', OLD.website),
            json_object('id', NEW.id, 'display_name', NEW.display_name, 'email', NEW.email,
                        'organization_name', NEW.organization_name,
                        'description', NEW.description, 'website', NEW.website),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_issuers_delete
AFTER DELETE ON issuers FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('DELETE', 'issuers', json_object('id', OLD.id),
            json_object('id', OLD.id, 'display_name', OLD.display_name, 'email', OLD.email,
                        'organization_name', OLD.organization_name,
                        'description', OLD.description, 'website', OLD.website),
            NULL, (SELECT current_user FROM app_context WHERE id = 1));
END;

-- tokens --------------------------------------------------------
CREATE TRIGGER IF NOT EXISTS log_tokens_insert
AFTER INSERT ON blockchain_tokens FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('CREATE', 'blockchain_tokens', json_object('id', NEW.id), NULL,
            json_object('id', NEW.id, 'evm_network', NEW.evm_network,
                        'smart_contract', NEW.smart_contract, 'symbol', NEW.symbol,
                        'decimals', NEW.decimals, 'is_active', NEW.is_active),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_tokens_update
AFTER UPDATE ON blockchain_tokens FOR EACH ROW
WHEN OLD.evm_network IS NOT NEW.evm_network OR OLD.smart_contract IS NOT NEW.smart_contract
  OR OLD.symbol IS NOT NEW.symbol OR OLD.decimals IS NOT NEW.decimals
  OR OLD.is_active IS NOT NEW.is_active
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('UPDATE', 'blockchain_tokens', json_object('id', NEW.id),
            json_object('id', OLD.id, 'evm_network', OLD.evm_network,
                        'smart_contract', OLD.smart_contract, 'symbol', OLD.symbol,
                        'decimals', OLD.decimals, 'is_active', OLD.is_active),
            json_object('id', NEW.id, 'evm_network', NEW.evm_network,
                        'smart_contract', NEW.smart_contract, 'symbol', NEW.symbol,
                        'decimals', NEW.decimals, 'is_active', NEW.is_active),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_tokens_delete
AFTER DELETE ON blockchain_tokens FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('DELETE', 'blockchain_tokens', json_object('id', OLD.id),
            json_object('id', OLD.id, 'evm_network', OLD.evm_network,
                        'smart_contract', OLD.smart_contract, 'symbol', OLD.symbol,
                        'decimals', OLD.decimals, 'is_active', OLD.is_active),
            NULL, (SELECT current_user FROM app_context WHERE id = 1));
END;

-- contracts -----------------------------------------------------
CREATE TRIGGER IF NOT EXISTS log_contracts_insert
AFTER INSERT ON blockchain_contracts FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('CREATE', 'blockchain_contracts', json_object('id', NEW.id), NULL,
            json_object('id', NEW.id, 'issuer_id', NEW.issuer_id,
                        'flavour_id', NEW.flavour_id, 'name', NEW.name,
                        'evm_network', NEW.evm_network,
                        'evm_contract_address', NEW.evm_contract_address,
                        'deployment_tx_hash', NEW.deployment_tx_hash,
                        'deployed_block', NEW.deployed_block,
                        'config', json(NEW.config),
                        'config_schema_version', NEW.config_schema_version),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_contracts_update
AFTER UPDATE ON blockchain_contracts FOR EACH ROW
WHEN OLD.issuer_id IS NOT NEW.issuer_id OR OLD.flavour_id IS NOT NEW.flavour_id
  OR OLD.name IS NOT NEW.name OR OLD.evm_network IS NOT NEW.evm_network
  OR OLD.evm_contract_address IS NOT NEW.evm_contract_address
  OR OLD.deployment_tx_hash IS NOT NEW.deployment_tx_hash
  OR OLD.deployed_block IS NOT NEW.deployed_block OR OLD.config IS NOT NEW.config
  OR OLD.config_schema_version IS NOT NEW.config_schema_version
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('UPDATE', 'blockchain_contracts', json_object('id', NEW.id),
            json_object('id', OLD.id, 'issuer_id', OLD.issuer_id,
                        'flavour_id', OLD.flavour_id, 'name', OLD.name,
                        'evm_network', OLD.evm_network,
                        'evm_contract_address', OLD.evm_contract_address,
                        'deployment_tx_hash', OLD.deployment_tx_hash,
                        'deployed_block', OLD.deployed_block,
                        'config', json(OLD.config),
                        'config_schema_version', OLD.config_schema_version),
            json_object('id', NEW.id, 'issuer_id', NEW.issuer_id,
                        'flavour_id', NEW.flavour_id, 'name', NEW.name,
                        'evm_network', NEW.evm_network,
                        'evm_contract_address', NEW.evm_contract_address,
                        'deployment_tx_hash', NEW.deployment_tx_hash,
                        'deployed_block', NEW.deployed_block,
                        'config', json(NEW.config),
                        'config_schema_version', NEW.config_schema_version),
            (SELECT current_user FROM app_context WHERE id = 1));
END;

CREATE TRIGGER IF NOT EXISTS log_contracts_delete
AFTER DELETE ON blockchain_contracts FOR EACH ROW
BEGIN
    INSERT INTO audit_logs (action, table_name, record_pk, old_data, new_data, changed_by)
    VALUES ('DELETE', 'blockchain_contracts', json_object('id', OLD.id),
            json_object('id', OLD.id, 'issuer_id', OLD.issuer_id,
                        'flavour_id', OLD.flavour_id, 'name', OLD.name,
                        'evm_network', OLD.evm_network,
                        'evm_contract_address', OLD.evm_contract_address,
                        'deployment_tx_hash', OLD.deployment_tx_hash,
                        'deployed_block', OLD.deployed_block,
                        'config', json(OLD.config),
                        'config_schema_version', OLD.config_schema_version),
            NULL, (SELECT current_user FROM app_context WHERE id = 1));
END;
