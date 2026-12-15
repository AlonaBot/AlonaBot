# 工具策略

本页说明工具与托管操作策略的查询、覆盖端点及持久化规则，面向管理员与管理客户端作者。
更新时机：工具策略端点、取值或持久化规则变化时。

## 端点

`GET`/`PUT /api/v2/tools/policies`，写 `{"plugin_id":"demo","service":"echo","policy":"deny"}` 或原子批量 `{"items":[…]}`；allow/confirm/deny/inherit，inherit 删除覆盖。

`GET /api/v2/tools/policies` 列出在线及已提交休眠工具声明、当前代次托管操作和已保存覆盖。两类身份可共用 `plugin_id/name` 键。使用 `GET`/`PUT` `/api/v2/profiles/default/tools` 读取或增量更新同一份全局覆盖，`inherit` 删除给定键。

## 校验与事务

默认配置文件 PUT 与全局批量入口共用条目校验和事务。默认配置文件请求中，同一全局键指定不同策略时，整批返回 400 / `INVALID_ARGUMENT`。其他配置文件分别保存工具与操作策略。

## 动态操作的持久化

动态操作同步在成功响应前写入 `plugin_operation`，卸载时随安装状态事务清理。管理策略目录中的 `default` 对未声明项返回 `unknown`，`override` 的 `inherit` 表示未设置覆盖；操作策略键在休眠与恢复过程中保持一致。

SDK 侧的授权见[工具授权与托管操作](../sdk/tool-authorization.md)。
