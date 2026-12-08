CREATE TABLE capture (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    version INTEGER NOT NULL,
    epoch TEXT NOT NULL,
    seq INTEGER NOT NULL DEFAULT 0,
    retention INTEGER NOT NULL DEFAULT 0,
    clean INTEGER NOT NULL DEFAULT 1,
    observed INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE traces (
    trace_id TEXT PRIMARY KEY,
    root_span_id TEXT,
    event_id TEXT NOT NULL,
    event_type TEXT NOT NULL,
    root_category TEXT NOT NULL,
    title TEXT NOT NULL,
    source TEXT NOT NULL,
    target TEXT NOT NULL,
    started_at INTEGER NOT NULL,
    observed_at INTEGER NOT NULL,
    ended_at INTEGER,
    status TEXT NOT NULL,
    reason TEXT NOT NULL,
    incomplete INTEGER NOT NULL DEFAULT 0,
    component_steps INTEGER NOT NULL DEFAULT 0,
    expired INTEGER NOT NULL DEFAULT 0,
    first_seq INTEGER NOT NULL,
    last_seq INTEGER NOT NULL
);
CREATE INDEX traces_order ON traces(started_at, trace_id);
CREATE INDEX traces_entry ON traces(root_category, started_at, trace_id);
CREATE INDEX traces_source ON traces(source, started_at, trace_id);
CREATE INDEX traces_event ON traces(event_id, started_at, trace_id);
CREATE INDEX traces_sequence ON traces(last_seq);

CREATE TABLE spans (
    span_id TEXT PRIMARY KEY,
    trace_id TEXT,
    parent_span_id TEXT,
    category TEXT NOT NULL,
    operation TEXT NOT NULL,
    name TEXT NOT NULL,
    source TEXT NOT NULL,
    target TEXT NOT NULL,
    started_at INTEGER NOT NULL,
    observed_at INTEGER NOT NULL,
    ended_at INTEGER,
    status TEXT NOT NULL,
    error_code INTEGER NOT NULL,
    reason TEXT NOT NULL,
    partial INTEGER NOT NULL,
    phase TEXT NOT NULL,
    matched_event_id TEXT NOT NULL,
    ack_count INTEGER NOT NULL,
    receipt INTEGER NOT NULL DEFAULT 0,
    accepted INTEGER NOT NULL DEFAULT 0,
    rejected INTEGER NOT NULL DEFAULT 0,
    unknown INTEGER NOT NULL DEFAULT 0,
    not_attempted INTEGER NOT NULL DEFAULT 0,
    session_id TEXT,
    generation_id TEXT,
    report_key BLOB,
    attributes BLOB,
    trace_link_reason TEXT NOT NULL DEFAULT '',
    first_seq INTEGER NOT NULL,
    last_seq INTEGER NOT NULL
);
CREATE UNIQUE INDEX spans_report ON spans(report_key) WHERE report_key IS NOT NULL;
CREATE INDEX spans_parent ON spans(trace_id, parent_span_id, started_at, span_id);
CREATE INDEX spans_source ON spans(source, trace_id, first_seq);
CREATE INDEX spans_category ON spans(category, trace_id, first_seq);
CREATE INDEX spans_retention ON spans(observed_at, span_id);
CREATE INDEX spans_sequence ON spans(last_seq);

CREATE TABLE call_bindings (
    session_id TEXT NOT NULL,
    call_id TEXT NOT NULL,
    span_id TEXT NOT NULL,
    trace_id TEXT,
    PRIMARY KEY(session_id, call_id)
);
CREATE INDEX bindings_span ON call_bindings(span_id);

CREATE TABLE log_files (
    file_id TEXT PRIMARY KEY,
    local_day TEXT NOT NULL,
    volume INTEGER NOT NULL,
    next_offset INTEGER NOT NULL
);
CREATE TABLE log_locations (
    record_id TEXT PRIMARY KEY,
    file_id TEXT NOT NULL,
    local_day TEXT NOT NULL,
    volume INTEGER NOT NULL,
    offset INTEGER NOT NULL,
    length INTEGER NOT NULL,
    logged_at INTEGER NOT NULL,
    source TEXT NOT NULL,
    level INTEGER NOT NULL,
    trace_id TEXT,
    span_id TEXT,
    session_id TEXT NOT NULL,
    call_id TEXT NOT NULL,
    trace_hint TEXT NOT NULL,
    first_seq INTEGER NOT NULL,
    last_seq INTEGER NOT NULL
);
CREATE UNIQUE INDEX locations_order ON log_locations(local_day, volume, offset);
CREATE INDEX locations_file ON log_locations(file_id, offset);
CREATE INDEX locations_source ON log_locations(source, local_day, volume, offset);
CREATE INDEX locations_level ON log_locations(level, local_day, volume, offset);
CREATE INDEX locations_time ON log_locations(logged_at, local_day, volume, offset);
CREATE INDEX locations_trace ON log_locations(trace_id, local_day, volume, offset);
CREATE INDEX locations_span ON log_locations(trace_id, span_id, local_day, volume, offset);
CREATE INDEX locations_span_binding ON log_locations(span_id);
CREATE INDEX locations_call ON log_locations(session_id, call_id) WHERE span_id IS NULL;
CREATE INDEX locations_standalone ON log_locations(logged_at, record_id) WHERE trace_id IS NULL;
CREATE INDEX locations_sequence ON log_locations(last_seq);

CREATE TABLE capture_gaps (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    reason TEXT NOT NULL,
    from_time INTEGER NOT NULL,
    to_time INTEGER NOT NULL,
    count INTEGER,
    trace_id TEXT,
    file_id TEXT,
    first_seq INTEGER NOT NULL
);
CREATE INDEX gaps_time ON capture_gaps(from_time, to_time);
CREATE INDEX gaps_trace ON capture_gaps(trace_id, from_time);
