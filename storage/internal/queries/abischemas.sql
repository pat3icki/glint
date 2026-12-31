-- name: UpsertABISchema :exec
INSERT INTO blockchain.flavour_abi_schemas (flavour, type, name, data, call_kind, state_mutability)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (flavour, type, name) DO UPDATE SET
    data = EXCLUDED.data,
    call_kind = EXCLUDED.call_kind,
    state_mutability = EXCLUDED.state_mutability;

-- name: GetABISchema :one
SELECT data, call_kind, state_mutability
FROM blockchain.flavour_abi_schemas
WHERE flavour = $1 AND type = $2 AND name = $3;

-- name: ListABISchemas :many
SELECT flavour, type, name, data, call_kind, state_mutability
FROM blockchain.flavour_abi_schemas
WHERE flavour = $1 AND type = $2
ORDER BY name;

-- name: ListABISchemasByFlavour :many
SELECT flavour, type, name, data, call_kind, state_mutability
FROM blockchain.flavour_abi_schemas
WHERE flavour = $1
ORDER BY type, name;
