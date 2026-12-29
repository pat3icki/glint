-- name: AdvanceCursor :exec
INSERT INTO blockchain.event_ingestion_cursors
    (contract_id, indexer_name, last_block_number, last_block_hash)
VALUES (
    sqlc.arg(contract_id),
    sqlc.arg(indexer_name),
    sqlc.arg(last_block_number),
    NULLIF(sqlc.arg(last_block_hash)::text, '')::blockchain.evm_hash32
)
ON CONFLICT (contract_id, indexer_name) DO UPDATE SET
    last_block_number = EXCLUDED.last_block_number,
    last_block_hash   = EXCLUDED.last_block_hash;

-- name: GetCursor :one
SELECT last_block_number,
       (COALESCE(last_block_hash::text, ''))::text AS last_block_hash
FROM blockchain.event_ingestion_cursors
WHERE contract_id = sqlc.arg(contract_id)
  AND indexer_name = sqlc.arg(indexer_name);

-- name: GetLatestBlock :one
-- The last block already covered for a contract. The newest event block may be
-- only partly saved, so it counts as one block earlier.
SELECT latest.block::bigint AS block
FROM (
    SELECT COALESCE(
        GREATEST(
            (SELECT MAX(cu.last_block_number)
             FROM blockchain.event_ingestion_cursors cu
             WHERE cu.contract_id = c.id),
            (SELECT MAX(e.block_number) - 1
             FROM blockchain.contract_events e
             WHERE e.contract_id = c.id)
        ),
        c.deployed_block - 1
    ) AS block
    FROM blockchain.contracts c
    WHERE c.id = sqlc.arg(contract_id)
) latest
WHERE latest.block IS NOT NULL;
