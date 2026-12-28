-- name: InsertEvent :one
INSERT INTO blockchain.contract_events
    (contract_id, flavour_id, event_type, schema_version,
     tx_hash, log_index, block_number, block_hash, block_timestamp,
     emitter, topics, data)
VALUES (
    sqlc.arg(contract_id),
    sqlc.arg(flavour_id),
    sqlc.arg(event_type),
    sqlc.arg(schema_version),
    sqlc.arg(tx_hash),
    sqlc.arg(log_index),
    sqlc.arg(block_number),
    NULLIF(sqlc.arg(block_hash)::text, '')::blockchain.evm_hash32,
    sqlc.arg(block_timestamp)::timestamptz,
    sqlc.arg(emitter),
    sqlc.arg(topics),
    sqlc.arg(data)
)
ON CONFLICT (contract_id, tx_hash, log_index) DO NOTHING
RETURNING id;
