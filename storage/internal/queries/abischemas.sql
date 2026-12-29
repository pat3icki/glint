-- name: UpsertABISchema :exec
INSERT INTO blockchain.flavour_abi_schemas (flavour, type, name, data)
VALUES ($1, $2, $3, $4)
ON CONFLICT (flavour, type, name) DO UPDATE SET
    data = EXCLUDED.data;

-- name: GetABISchema :one
SELECT data
FROM blockchain.flavour_abi_schemas
WHERE flavour = $1 AND type = $2 AND name = $3;

-- name: ListABISchemas :many
SELECT flavour, type, name, data
FROM blockchain.flavour_abi_schemas
WHERE flavour = $1 AND type = $2
ORDER BY name;

-- name: ListABISchemasByFlavour :many
SELECT flavour, type, name, data
FROM blockchain.flavour_abi_schemas
WHERE flavour = $1
ORDER BY type, name;
