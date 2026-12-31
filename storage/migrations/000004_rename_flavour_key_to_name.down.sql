DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = 'blockchain'
          AND table_name = 'glint_flavours'
          AND column_name = 'flavour_name'
    ) THEN
        ALTER TABLE blockchain.glint_flavours RENAME COLUMN flavour_name TO flavour_key;
    END IF;
END $$;
