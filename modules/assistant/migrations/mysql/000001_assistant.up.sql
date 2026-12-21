-- assistant module schema: conversations, messages, proposals, events, and
-- the one-row site brief. Runs in schema_migrations_assistant. No FK across
-- module boundaries: owner_id indexes the users table loosely.
CREATE TABLE IF NOT EXISTS assistant_conversations (
    id              BIGINT AUTO_INCREMENT PRIMARY KEY,
    owner_id        BIGINT NOT NULL,
    title           TEXT NOT NULL,
    status          VARCHAR(32) NOT NULL,
    last_seq        BIGINT NOT NULL DEFAULT 0,
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    last_message_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    KEY idx_assistant_conversations_owner (owner_id, status)
);
CREATE TABLE IF NOT EXISTS assistant_messages (
    id                BIGINT AUTO_INCREMENT PRIMARY KEY,
    conversation_id   BIGINT NOT NULL,
    role              VARCHAR(32) NOT NULL,
    text              TEXT NOT NULL,
    state             VARCHAR(32) NOT NULL,
    page_context      TEXT NOT NULL,
    trace             TEXT NOT NULL,
    error_code        VARCHAR(64) NOT NULL DEFAULT '',
    error_message     TEXT NOT NULL,
    prompt_tokens     INT NOT NULL DEFAULT 0,
    completion_tokens INT NOT NULL DEFAULT 0,
    client_message_id VARCHAR(128) NOT NULL DEFAULT '',
    created_at        DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    KEY idx_assistant_messages_conversation (conversation_id, id),
    KEY idx_assistant_messages_client (conversation_id, client_message_id)
);
CREATE TABLE IF NOT EXISTS assistant_proposals (
    id              BIGINT AUTO_INCREMENT PRIMARY KEY,
    conversation_id BIGINT NOT NULL,
    message_id      BIGINT NOT NULL DEFAULT 0,
    kind            VARCHAR(64) NOT NULL,
    title           TEXT NOT NULL,
    summary         TEXT NOT NULL,
    changes         TEXT NOT NULL,
    preview         TEXT NOT NULL,
    risk            VARCHAR(16) NOT NULL DEFAULT '',
    state           VARCHAR(32) NOT NULL,
    arguments       TEXT NOT NULL,
    fingerprint     VARCHAR(128) NOT NULL DEFAULT '',
    job_id          VARCHAR(64) NOT NULL DEFAULT '',
    result          TEXT NOT NULL,
    undo            TEXT NOT NULL,
    followups       TEXT NOT NULL,
    confirmed_by    BIGINT NOT NULL DEFAULT 0,
    error_code      VARCHAR(64) NOT NULL DEFAULT '',
    error_message   TEXT NOT NULL,
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    decided_at      DATETIME NULL,
    applied_at      DATETIME NULL,
    KEY idx_assistant_proposals_conversation (conversation_id, state)
);
CREATE TABLE IF NOT EXISTS assistant_events (
    seq             BIGINT NOT NULL,
    conversation_id BIGINT NOT NULL,
    type            VARCHAR(64) NOT NULL,
    payload         TEXT NOT NULL,
    created_at      DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (conversation_id, seq)
);
CREATE TABLE IF NOT EXISTS assistant_site_brief (
    id         INT PRIMARY KEY CHECK (id = 1),
    brief      TEXT NOT NULL,
    updated_by BIGINT NOT NULL DEFAULT 0,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
