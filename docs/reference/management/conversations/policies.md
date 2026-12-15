# 命令与工具策略

本页说明命令策略、工具与托管操作策略的查询与覆盖端点、约束范围、返回字段及持久化规则，面向管理员与管理客户端作者。
更新时机：策略端点、返回字段、取值、约束范围或持久化规则变化时。

## 命令策略

### 命令策略端点

`GET`/`PUT` `/api/v2/plugins/{id}/policies`。GET 返回在线或已提交休眠路由、策略与名称覆盖。

### 约束范围

命令策略（含插件作用域）只约束命令路由。事件仍按全局禁止、会话访问、配置文件插件开关与路由声明的权限判断。

### 返回字段

命令策略查询始终为每条命令返回布尔字段 `dynamic_availability`，表示是否登记了 `AvailableWhen`。

命令查询的 `match` 为 `path`、`regex`、`keyword`、`startswith`、`endswith`、`fullmatch` 或 `raw`。正则路由附带 `regex`，文本匹配路由附带 `patterns`，启用忽略大小写时返回 `ignore_case: true`。

## 工具与托管操作策略

### 工具策略端点

`GET`/`PUT /api/v2/tools/policies`，写 `{"plugin_id":"demo","service":"echo","policy":"deny"}` 或原子批量 `{"items":[…]}`；allow/confirm/deny/inherit，inherit 删除覆盖。

`GET /api/v2/tools/policies` 列出在线及已提交休眠工具声明、当前代次托管操作和已保存覆盖。两类身份可共用 `plugin_id/name` 键。使用 `GET`/`PUT` `/api/v2/profiles/default/tools` 读取或增量更新同一份全局覆盖，`inherit` 删除给定键。

### 校验与事务

默认配置文件 PUT 与全局批量入口共用条目校验和事务。默认配置文件请求中，同一全局键指定不同策略时，整批返回 400 / `INVALID_ARGUMENT`。其他配置文件分别保存工具与操作策略。

### 动态操作的持久化

动态操作同步在成功响应前写入 `plugin_operation`，卸载时随安装状态事务清理。管理策略目录中的 `default` 对未声明项返回 `unknown`，`override` 的 `inherit` 表示未设置覆盖；操作策略键在休眠与恢复过程中保持一致。

工具固定服务的协议见[工具服务](../../protocol/builtin-services.md#工具服务)，SDK 侧的确认用法见[每次操作都请求确认](https://alonabot.github.io/docs/advanced/services#每次操作都请求确认)。
