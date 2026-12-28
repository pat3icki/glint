ALTER TABLE blockchain.glint_flavours
    DROP COLUMN IF EXISTS chain_id,
    DROP COLUMN IF EXISTS network;
