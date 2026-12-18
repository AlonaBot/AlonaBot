CREATE TABLE IF NOT EXISTS executions (
    id TEXT PRIMARY KEY, trace_id TEXT NOT NULL, started_at_ms INTEGER NOT NULL,
    detail TEXT NOT NULL, body TEXT, preview TEXT
);
CREATE INDEX IF NOT EXISTS executions_trace ON executions(trace_id, started_at_ms);
