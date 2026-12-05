ALTER TABLE flags ADD COLUMN rules JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(rules) = 'array');
ALTER TABLE config_events ADD COLUMN rules JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(rules) = 'array');
