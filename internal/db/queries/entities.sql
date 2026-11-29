-- name: UpsertEntity :exec
INSERT INTO blockchain_contract_entities
    (contract_id, flavour_id, entity_type, entity_key, state,
     schema_version, last_event_id, last_block)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (contract_id, entity_type, entity_key) DO UPDATE SET
    state          = excluded.state,
    schema_version = excluded.schema_version,
    last_event_id  = excluded.last_event_id,
    last_block     = excluded.last_block;

-- name: DeleteEntity :exec
DELETE FROM blockchain_contract_entities
WHERE contract_id = ? AND entity_type = ? AND entity_key = ?;

-- name: GetEntity :one
SELECT contract_id, flavour_id, entity_type, entity_key, state,
       schema_version, COALESCE(last_event_id, 0), COALESCE(last_block, 0)
FROM blockchain_contract_entities
WHERE contract_id = ? AND entity_type = ? AND entity_key = ?;
