-- 两表均引用 install；软卸载记录仍持有策略。default 优先，同名策略保留最严格值。
INSERT INTO tool_policy (plugin_id, service_name, policy)
SELECT plugin_id, name, MAX(CASE policy
    WHEN 'allow' THEN 1
    WHEN 'confirm' THEN 2
    WHEN 'deny' THEN 3
END)
FROM profile_tool
WHERE profile_id = 'default'
  AND policy IN ('allow', 'confirm', 'deny')
GROUP BY plugin_id, name
ON CONFLICT(plugin_id, service_name) DO UPDATE SET policy = excluded.policy;

DELETE FROM profile_tool WHERE profile_id = 'default';

-- 保留旧目录到同一事务的 Go 数据迁移读取完成。
DROP INDEX chat_last_seen;
ALTER TABLE chat RENAME TO previous_chat;
CREATE TABLE chat (
  adapter_id  TEXT NOT NULL,
  chat_id     TEXT NOT NULL,
  chat_type   TEXT NOT NULL,
  title       TEXT NOT NULL,
  instance_id TEXT NOT NULL,
  first_seen  INTEGER NOT NULL,
  last_seen   INTEGER NOT NULL,
  PRIMARY KEY (instance_id, chat_id)
);
CREATE INDEX chat_last_seen ON chat(last_seen DESC, instance_id, chat_id);
