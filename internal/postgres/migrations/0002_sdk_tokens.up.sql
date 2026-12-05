CREATE TABLE sdk_tokens (
    id             TEXT PRIMARY KEY,
    environment_id TEXT NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    digest         BYTEA NOT NULL UNIQUE CHECK (octet_length(digest) = 32),
    created_at     TIMESTAMPTZ NOT NULL
);

CREATE INDEX sdk_tokens_environment_idx ON sdk_tokens (environment_id, created_at, id);
