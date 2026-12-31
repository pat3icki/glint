-- ============================================================
-- ABI SCHEMA EXECUTION METADATA
-- ============================================================
-- Function ABI schemas carry how the method should be executed:
--   call_kind        : 'none' (event/error), 'caller' (pure/view), 'transact' (nonpayable/payable)
--   state_mutability : 'none' (event/error), 'pure', 'view', 'nonpayable', 'payable'
-- Existing function rows default to ('none', 'none') until the flavour's ABI
-- schemas are regenerated and re-upserted from the plugin ABI.
-- ============================================================
ALTER TABLE blockchain.flavour_abi_schemas
    ADD COLUMN call_kind TEXT NOT NULL DEFAULT 'none',
    ADD COLUMN state_mutability TEXT NOT NULL DEFAULT 'none';

ALTER TABLE blockchain.flavour_abi_schemas
    ADD CONSTRAINT flavour_abi_schemas_call_kind_check
        CHECK (call_kind IN ('none', 'caller', 'transact')),
    ADD CONSTRAINT flavour_abi_schemas_state_mutability_check
        CHECK (state_mutability IN ('none', 'pure', 'view', 'nonpayable', 'payable')),
    ADD CONSTRAINT flavour_abi_schemas_execution_meta_check
        CHECK (
            (type <> 'function' AND call_kind = 'none' AND state_mutability = 'none')
            OR (type = 'function' AND (
                (call_kind = 'none' AND state_mutability = 'none')
                OR (call_kind = 'caller' AND state_mutability IN ('pure', 'view'))
                OR (call_kind = 'transact' AND state_mutability IN ('nonpayable', 'payable'))
            ))
        );
