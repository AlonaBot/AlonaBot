-- 保存动态操作描述，供休眠恢复和管理界面继续展示。
ALTER TABLE plugin_operation ADD COLUMN description TEXT NOT NULL DEFAULT '';

-- 新建凭据进入首次配置，已有状态库按已完成处理。
ALTER TABLE admin_credential ADD COLUMN first_config_pending INTEGER NOT NULL DEFAULT 0;
ALTER TABLE admin_credential ADD COLUMN custom_token INTEGER NOT NULL DEFAULT 0;
ALTER TABLE admin_session ADD COLUMN persistent INTEGER NOT NULL DEFAULT 0;
