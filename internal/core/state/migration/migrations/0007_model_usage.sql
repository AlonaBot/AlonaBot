CREATE TABLE model_usage (
    id TEXT PRIMARY KEY, trace_id TEXT NOT NULL, run_id TEXT NOT NULL, turn_id TEXT NOT NULL,
    instance_id TEXT NOT NULL, account_id TEXT NOT NULL, user_id TEXT NOT NULL,
    chat_id TEXT NOT NULL, plugin_id TEXT NOT NULL, profile_id TEXT NOT NULL,
    started_at_ms INTEGER NOT NULL, duration_ms INTEGER NOT NULL, status TEXT NOT NULL, error_code TEXT NOT NULL,
    target_provider TEXT NOT NULL, target_model TEXT NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL,
    key_id TEXT NOT NULL, cooldown_ms INTEGER, first_delta_ms INTEGER, http_status INTEGER NOT NULL,
    rate_limited INTEGER NOT NULL, fallback_reason TEXT NOT NULL,
    input_tokens INTEGER, output_tokens INTEGER, reasoning_tokens INTEGER, cache_read_tokens INTEGER, cache_write_tokens INTEGER
);
CREATE INDEX model_usage_time ON model_usage(started_at_ms);
CREATE INDEX model_usage_user ON model_usage(instance_id, user_id, started_at_ms);

ALTER TABLE tool_policy ADD COLUMN permissions TEXT;
