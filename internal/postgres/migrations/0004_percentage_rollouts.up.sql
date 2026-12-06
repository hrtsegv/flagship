ALTER TABLE flags ADD COLUMN rollout_percent SMALLINT CHECK (rollout_percent BETWEEN 0 AND 100);
ALTER TABLE config_events ADD COLUMN rollout_percent SMALLINT CHECK (rollout_percent BETWEEN 0 AND 100);
