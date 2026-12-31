-- name: UpsertFlavour :one
INSERT INTO blockchain.glint_flavours
    (id, flavour_name, display_name, description, abi, config_schema, schema_version, network, chain_id)
VALUES (
    sqlc.arg(id),
    sqlc.arg(flavour_name),
    sqlc.arg(display_name),
    sqlc.arg(description),
    sqlc.arg(abi),
    sqlc.arg(config_schema),
    sqlc.arg(schema_version),
    sqlc.arg(network),
    sqlc.arg(chain_id)
)
ON CONFLICT (flavour_name) DO UPDATE SET
    display_name   = EXCLUDED.display_name,
    description    = EXCLUDED.description,
    abi            = EXCLUDED.abi,
    config_schema  = EXCLUDED.config_schema,
    schema_version = EXCLUDED.schema_version,
    network        = EXCLUDED.network,
    chain_id       = EXCLUDED.chain_id
RETURNING id;

-- name: GetFlavourByName :one
SELECT id, flavour_name, display_name, COALESCE(description, '') AS description,
       abi, config_schema, schema_version, is_active, network, chain_id
FROM blockchain.glint_flavours
WHERE flavour_name = $1;

-- name: UpsertEventType :exec
INSERT INTO blockchain.flavour_event_types
    (flavour_id, event_type, category, topic0, abi_fragment, data_schema, schema_version)
VALUES (
    sqlc.arg(flavour_id),
    sqlc.arg(event_type),
    sqlc.arg(category),
    NULLIF(sqlc.arg(topic0)::text, '')::blockchain.evm_hash32,
    NULLIF(sqlc.arg(abi_fragment)::text, '')::jsonb,
    sqlc.arg(data_schema),
    sqlc.arg(schema_version)
)
ON CONFLICT (flavour_id, event_type) DO UPDATE SET
    category       = EXCLUDED.category,
    topic0         = EXCLUDED.topic0,
    abi_fragment   = EXCLUDED.abi_fragment,
    data_schema    = EXCLUDED.data_schema,
    schema_version = EXCLUDED.schema_version;

-- name: UpsertEntityType :exec
INSERT INTO blockchain.flavour_entity_types
    (flavour_id, entity_type, description, state_schema, schema_version)
VALUES (
    sqlc.arg(flavour_id),
    sqlc.arg(entity_type),
    sqlc.arg(description),
    sqlc.arg(state_schema),
    sqlc.arg(schema_version)
)
ON CONFLICT (flavour_id, entity_type) DO UPDATE SET
    description    = EXCLUDED.description,
    state_schema   = EXCLUDED.state_schema,
    schema_version = EXCLUDED.schema_version;

-- name: ListFlavours :many
SELECT id, flavour_name, display_name, COALESCE(description, '') AS description,
       abi, config_schema, schema_version, is_active, network, chain_id
FROM blockchain.glint_flavours
ORDER BY flavour_name;

-- name: GetFlavourByContractAddress :one
SELECT f.id, f.flavour_name, f.display_name, COALESCE(f.description, '') AS description,
       f.abi, f.config_schema, f.schema_version, f.is_active, f.network, f.chain_id
FROM blockchain.glint_flavours f
JOIN blockchain.contracts c ON c.flavour_id = f.id
WHERE c.evm_network = $1 AND c.evm_contract_address = $2;

-- name: GetFlavourByContractID :one
SELECT f.id, f.flavour_name, f.display_name, COALESCE(f.description, '') AS description,
       f.abi, f.config_schema, f.schema_version, f.is_active, f.network, f.chain_id
FROM blockchain.glint_flavours f
JOIN blockchain.contracts c ON c.flavour_id = f.id
WHERE c.id = sqlc.arg(contract_id);
