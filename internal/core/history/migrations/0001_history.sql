BEGIN;
CREATE TABLE schema_version (archive INTEGER PRIMARY KEY, version INTEGER NOT NULL);
CREATE TABLE messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session TEXT NOT NULL,
    mid TEXT,
    stamp INTEGER,
    body BLOB,
    deleted INTEGER NOT NULL DEFAULT 0,
    UNIQUE(session, mid)
);
CREATE INDEX history_page ON messages(session, deleted, stamp, id);
INSERT INTO schema_version VALUES (1, 1);
COMMIT;
