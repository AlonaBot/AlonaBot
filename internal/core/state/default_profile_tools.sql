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
