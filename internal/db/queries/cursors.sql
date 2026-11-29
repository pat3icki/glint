-- name: AdvanceCursor :exec
INSERT INTO blockchain_event_ingestion_cursors
    (contract_id, indexer_name, last_block_number, last_block_hash)
VALUES (?, ?, ?, ?)
ON CONFLICT (contract_id, indexer_name) DO UPDATE SET
    last_block_number = excluded.last_block_number,
    last_block_hash   = excluded.last_block_hash;

-- name: GetCursor :one
SELECT last_block_number, last_block_hash
FROM blockchain_event_ingestion_cursors
WHERE contract_id = ? AND indexer_name = ?;
