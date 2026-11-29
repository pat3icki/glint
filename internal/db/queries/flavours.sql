-- name: UpsertFlavour :one
INSERT INTO blockchain_glint_flavours
    (id, flavour_key, display_name, description, abi, config_schema, schema_version)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (flavour_key) DO UPDATE SET
    display_name   = excluded.display_name,
    description    = excluded.description,
    abi            = excluded.abi,
    config_schema  = excluded.config_schema,
    schema_version = excluded.schema_version
RETURNING id;

-- name: UpsertEventType :exec
INSERT INTO blockchain_flavour_event_types
    (flavour_id, event_type, category, topic0, abi_fragment, data_schema, schema_version)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (flavour_id, event_type) DO UPDATE SET
    category       = excluded.category,
    topic0         = excluded.topic0,
    abi_fragment   = excluded.abi_fragment,
    data_schema    = excluded.data_schema,
    schema_version = excluded.schema_version;

-- name: UpsertEntityType :exec
INSERT INTO blockchain_flavour_entity_types
    (flavour_id, entity_type, description, state_schema, schema_version)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (flavour_id, entity_type) DO UPDATE SET
    description    = excluded.description,
    state_schema   = excluded.state_schema,
    schema_version = excluded.schema_version;
