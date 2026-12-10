-- 持久化插件同步的动态操作目录，供休眠恢复时读取。
CREATE TABLE plugin_operation (
    plugin_id TEXT NOT NULL,
    name TEXT NOT NULL,
    default_policy INTEGER NOT NULL,
    effect INTEGER NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (plugin_id, name)
);
