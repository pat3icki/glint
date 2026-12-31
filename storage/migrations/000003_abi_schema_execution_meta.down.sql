ALTER TABLE blockchain.flavour_abi_schemas
    DROP CONSTRAINT IF EXISTS flavour_abi_schemas_execution_meta_check,
    DROP CONSTRAINT IF EXISTS flavour_abi_schemas_state_mutability_check,
    DROP CONSTRAINT IF EXISTS flavour_abi_schemas_call_kind_check,
    DROP COLUMN IF EXISTS call_kind,
    DROP COLUMN IF EXISTS state_mutability;
