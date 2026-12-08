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
