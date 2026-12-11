-- 持久化插件同步的动态操作目录，供休眠恢复时读取。
CREATE TABLE plugin_operation (
    plugin_id TEXT NOT NULL,
    name TEXT NOT NULL,
    default_policy INTEGER NOT NULL,
    effect INTEGER NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (plugin_id, name)
);

-- 生效配置直接携带当前内容，迁移事务内再由旧修订补入。
ALTER TABLE active_config ADD COLUMN config_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE active_config ADD COLUMN secret_paths TEXT NOT NULL DEFAULT '[]';
ALTER TABLE active_config ADD COLUMN corrections TEXT NOT NULL DEFAULT '[]';

-- Profile 的单份属性与身份一同保存，缺省值沿用既有继承和访问语义。
ALTER TABLE profile ADD COLUMN platform_settings TEXT NOT NULL DEFAULT '{}';
ALTER TABLE profile ADD COLUMN session_access_mode TEXT NOT NULL DEFAULT 'all'
    CHECK (session_access_mode IN ('all', 'allow', 'deny'));
ALTER TABLE profile ADD COLUMN session_access_sessions TEXT NOT NULL DEFAULT '[]';

ALTER TABLE plugin_state ADD COLUMN adapter_instances_restricted INTEGER NOT NULL DEFAULT 0;
