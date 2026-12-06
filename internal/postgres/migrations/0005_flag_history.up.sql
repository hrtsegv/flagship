CREATE TABLE flag_history (
    environment_id TEXT NOT NULL REFERENCES environments(id),
    config_version INT NOT NULL CHECK (config_version > 0),
    flag_id TEXT NOT NULL,
    actor TEXT NOT NULL,
    changed_at TIMESTAMPTZ NOT NULL,
    rollback_of INT,
    before_state JSONB,
    after_state JSONB,
    PRIMARY KEY (environment_id, config_version),
    UNIQUE (flag_id, config_version),
    CHECK (before_state IS NOT NULL OR after_state IS NOT NULL),
    FOREIGN KEY (flag_id, rollback_of) REFERENCES flag_history (flag_id, config_version)
);
