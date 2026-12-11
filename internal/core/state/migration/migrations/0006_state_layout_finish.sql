-- 内容转换完成后再删除旧表，失败时与转换和版本号一起回滚。
DROP TABLE config_revision;
DROP TABLE profile_platform;
DROP TABLE profile_session_access;
DROP TABLE plugin_adapter_restriction;
