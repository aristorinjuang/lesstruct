-- reactions module schema: one row per reader per post.
-- Runs in the module's own schema_migrations_reactions table. CREATE IF NOT
-- EXISTS keeps installs idempotent. No FK across module boundaries: rows left
-- behind by deleted content are inert because every read is keyed by a live
-- content ID, and user deletion removes rows explicitly.
CREATE TABLE IF NOT EXISTS reactions (
    content_id    INTEGER NOT NULL,
    user_id       INTEGER NOT NULL,
    claps         INTEGER NOT NULL DEFAULT 0,
    read_later_at INTEGER NOT NULL DEFAULT 0,
    created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (content_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_reactions_user_read_later ON reactions(user_id, read_later_at);
