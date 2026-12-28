-- name: UpsertEntity :exec
INSERT INTO blockchain.contract_entities
    (contract_id, flavour_id, entity_type, entity_key, state,
     schema_version, last_event_id, last_block)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (contract_id, entity_type, entity_key) DO UPDATE SET
    state          = EXCLUDED.state,
    schema_version = EXCLUDED.schema_version,
    last_event_id  = EXCLUDED.last_event_id,
    last_block     = EXCLUDED.last_block;

-- name: DeleteEntity :exec
DELETE FROM blockchain.contract_entities
WHERE contract_id = $1 AND entity_type = $2 AND entity_key = $3;

-- name: GetEntity :one
SELECT contract_id, flavour_id, entity_type, entity_key, state,
       schema_version,
       COALESCE(last_event_id, 0) AS last_event_id,
       COALESCE(last_block, 0) AS last_block
FROM blockchain.contract_entities
WHERE contract_id = $1 AND entity_type = $2 AND entity_key = $3;
