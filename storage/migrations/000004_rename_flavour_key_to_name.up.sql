-- Flavour identity is only FlavourName (unique string) and FlavourID (UUID).
-- There is no separate per-contract "flavour key"; the column actually stored
-- the flavour's name (e.g. "glintdough"), so rename it accordingly.
-- PostgreSQL carries the flavour_abi_schemas.flavour foreign key along with
-- the referenced column automatically.
-- Guarded so fresh databases created from 000001 already having flavour_name
-- apply this migration cleanly too.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM information_schema.columns
        WHERE table_schema = 'blockchain'
          AND table_name = 'glint_flavours'
          AND column_name = 'flavour_key'
    ) THEN
        ALTER TABLE blockchain.glint_flavours RENAME COLUMN flavour_key TO flavour_name;
    END IF;
END $$;
