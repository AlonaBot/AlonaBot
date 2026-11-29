-- 配置修订独立于不可变程序代次；操作记录用于丢失确认后的状态核对。
CREATE TABLE config_revision (
    plugin_id TEXT NOT NULL REFERENCES install(plugin_id) ON DELETE CASCADE,
    revision INTEGER NOT NULL,
    config_json TEXT NOT NULL,
    secret_paths TEXT NOT NULL,
    corrections TEXT NOT NULL,
    PRIMARY KEY (plugin_id, revision)
);
CREATE TABLE active_config (
    plugin_id TEXT PRIMARY KEY REFERENCES install(plugin_id) ON DELETE CASCADE,
    generation_id TEXT NOT NULL REFERENCES generation(generation_id),
    revision INTEGER NOT NULL
);
CREATE TABLE config_operation (
    operation_id TEXT PRIMARY KEY,
    plugin_id TEXT NOT NULL REFERENCES install(plugin_id) ON DELETE CASCADE,
    base_generation TEXT NOT NULL,
    base_revision INTEGER NOT NULL,
    revision INTEGER NOT NULL,
    session_id TEXT NOT NULL,
    state TEXT NOT NULL,
    mode TEXT NOT NULL,
    config_json TEXT NOT NULL,
    secret_paths TEXT NOT NULL,
    corrections TEXT NOT NULL,
    changed_paths TEXT NOT NULL,
    error_message TEXT NOT NULL,
    public_error_message TEXT NOT NULL
);
ALTER TABLE pending_config ADD COLUMN base_revision INTEGER NOT NULL DEFAULT 0;
INSERT INTO config_revision (plugin_id, revision, config_json, secret_paths, corrections)
SELECT p.plugin_id, 1, g.config_snapshot,
       COALESCE((SELECT json_group_array(path) FROM generation_secret_path WHERE generation_id = g.generation_id), '[]'),
       g.config_corrections
FROM plugin_state p JOIN generation g ON g.generation_id = p.active_generation;
INSERT INTO active_config (plugin_id, generation_id, revision)
SELECT plugin_id, active_generation, 1 FROM plugin_state WHERE active_generation IS NOT NULL;
UPDATE pending_config SET base_revision = COALESCE((SELECT revision FROM active_config WHERE plugin_id = pending_config.plugin_id), 0);
