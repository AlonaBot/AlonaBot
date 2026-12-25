CREATE TABLE IF NOT EXISTS executions (
    id TEXT PRIMARY KEY, trace_id TEXT NOT NULL, started_at_ms INTEGER NOT NULL,
    detail TEXT NOT NULL, body TEXT, preview TEXT
);
CREATE INDEX IF NOT EXISTS executions_trace ON executions(trace_id, started_at_ms);
CREATE INDEX IF NOT EXISTS executions_time ON executions(started_at_ms);
CREATE INDEX IF NOT EXISTS executions_body ON executions(started_at_ms) WHERE body IS NOT NULL;
CREATE INDEX IF NOT EXISTS executions_preview ON executions(started_at_ms) WHERE preview IS NOT NULL;
CREATE INDEX IF NOT EXISTS executions_content ON executions(started_at_ms) WHERE body IS NOT NULL OR preview IS NOT NULL;
CREATE INDEX IF NOT EXISTS traces_retention ON traces(observed_at, trace_id);
