-- assistant module schema: conversations, messages, proposals, events, and
-- the one-row site brief. Runs in schema_migrations_assistant. No FK across
-- module boundaries: owner_id indexes the users table loosely.
CREATE TABLE IF NOT EXISTS assistant_conversations (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    owner_id       INTEGER NOT NULL,
    title          TEXT NOT NULL,
    status         TEXT NOT NULL,
    last_seq       INTEGER NOT NULL DEFAULT 0,
    created_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_message_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_assistant_conversations_owner ON assistant_conversations(owner_id, status);
CREATE TABLE IF NOT EXISTS assistant_messages (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    conversation_id   INTEGER NOT NULL,
    role              TEXT NOT NULL,
    text              TEXT NOT NULL DEFAULT '',
    state             TEXT NOT NULL,
    page_context      TEXT NOT NULL DEFAULT '',
    trace             TEXT NOT NULL DEFAULT '',
    error_code        TEXT NOT NULL DEFAULT '',
    error_message     TEXT NOT NULL DEFAULT '',
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    client_message_id TEXT NOT NULL DEFAULT '',
    created_at        DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_assistant_messages_conversation ON assistant_messages(conversation_id, id);
CREATE INDEX IF NOT EXISTS idx_assistant_messages_client ON assistant_messages(conversation_id, client_message_id);
CREATE TABLE IF NOT EXISTS assistant_proposals (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    conversation_id INTEGER NOT NULL,
    message_id      INTEGER NOT NULL DEFAULT 0,
    kind            TEXT NOT NULL,
    title           TEXT NOT NULL,
    summary         TEXT NOT NULL DEFAULT '',
    changes         TEXT NOT NULL DEFAULT '',
    preview         TEXT NOT NULL DEFAULT '',
    risk            TEXT NOT NULL DEFAULT '',
    state           TEXT NOT NULL,
    arguments       TEXT NOT NULL DEFAULT '',
    fingerprint     TEXT NOT NULL DEFAULT '',
    job_id          TEXT NOT NULL DEFAULT '',
    result          TEXT NOT NULL DEFAULT '',
    undo            TEXT NOT NULL DEFAULT '',
    followups       TEXT NOT NULL DEFAULT '',
    confirmed_by    INTEGER NOT NULL DEFAULT 0,
    error_code      TEXT NOT NULL DEFAULT '',
    error_message   TEXT NOT NULL DEFAULT '',
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    decided_at      DATETIME,
    applied_at      DATETIME
);
CREATE INDEX IF NOT EXISTS idx_assistant_proposals_conversation ON assistant_proposals(conversation_id, state);
CREATE TABLE IF NOT EXISTS assistant_events (
    seq             INTEGER NOT NULL,
    conversation_id INTEGER NOT NULL,
    type            TEXT NOT NULL,
    payload         TEXT NOT NULL DEFAULT '',
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (conversation_id, seq)
);
CREATE TABLE IF NOT EXISTS assistant_site_brief (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    brief      TEXT NOT NULL DEFAULT '',
    updated_by INTEGER NOT NULL DEFAULT 0,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
