# 消息归档策略

本页说明 Profile 的消息归档开关与保留策略的管理端点，面向配置消息归档的管理员与管理客户端作者。
更新时机：归档策略字段或管理端点变化时。

## 管理端点

管理端经 `GET /api/v2/profiles/{id}/history` 读取、`PUT` 整体替换当前 Profile 的策略，含 `default`。例如 `{"enabled":true,"days":30,"per_session":10000}`。

## 保留规则

各 Profile 独立，缺省关闭，`days` 省略或为零时保留 30 天，`per_session` 省略或为零时不限条数。两项同时配置时先达到任一上限即清理。开启前须提示所有已安装插件均可读取已启用的归档。

插件读取归档的方式见[消息归档与平台补拉](../message/history.md)。
