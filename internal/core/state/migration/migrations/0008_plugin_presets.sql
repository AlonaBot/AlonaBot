CREATE TABLE plugin_preset (
    plugin_id TEXT NOT NULL REFERENCES install(plugin_id) ON DELETE CASCADE,
    id TEXT NOT NULL,
    name TEXT NOT NULL,
    preset_seq INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, id),
    UNIQUE (plugin_id, name),
    UNIQUE (plugin_id, preset_seq)
);

CREATE TABLE plugin_preset_override (
    plugin_id TEXT NOT NULL,
    preset_id TEXT NOT NULL,
    path TEXT NOT NULL,
    value TEXT NOT NULL,
    PRIMARY KEY (plugin_id, preset_id, path),
    FOREIGN KEY (plugin_id, preset_id) REFERENCES plugin_preset(plugin_id, id) ON DELETE CASCADE
);

ALTER TABLE profile_plugin ADD COLUMN preset_id TEXT NOT NULL DEFAULT '';
