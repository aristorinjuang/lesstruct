-- Runtime-managed post types: definitions created at runtime (API,
-- admin page, assistant) live here; built-in, config, and module types
-- stay in code and config. Runs in schema_migrations_posttypes_basic.
-- No foreign key to another module's table: content_items.post_type
-- references the slug loosely.
CREATE TABLE IF NOT EXISTS post_types (
    slug           TEXT PRIMARY KEY,
    name           TEXT NOT NULL,
    description    TEXT NOT NULL DEFAULT '',
    name_id        TEXT NOT NULL DEFAULT '',
    description_id TEXT NOT NULL DEFAULT '',
    supports       TEXT NOT NULL DEFAULT '[]',
    fields         TEXT NOT NULL DEFAULT '[]',
    system_fields  TEXT NOT NULL DEFAULT '[]',
    hidden         INTEGER NOT NULL DEFAULT 0,
    created_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
