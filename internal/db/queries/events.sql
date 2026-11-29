-- name: InsertEvent :one
INSERT INTO blockchain_contract_events
    (contract_id, flavour_id, event_type, schema_version,
     tx_hash, log_index, block_number, block_hash, block_timestamp,
     emitter, topics, data)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (contract_id, tx_hash, log_index) DO NOTHING
RETURNING id;
