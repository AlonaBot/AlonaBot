# 命令与工具策略

本页说明命令策略、工具与托管操作策略的查询与覆盖端点、约束范围、返回字段及持久化规则，面向管理员与管理客户端作者。
更新时机：策略端点、返回字段、取值、约束范围或持久化规则变化时。

## 命令策略

### 命令策略端点

`GET`/`PUT` `/api/v1/plugins/{id}/policies`。GET 返回在线或已提交休眠路由、策略与名称覆盖。

权限页可用 `GET /api/v1/commands/policies` 一次读取所有已安装组件，并可用 `PUT /api/v1/commands/policies` 通过 `{"items":[{"plugin_id":"demo","scope":{...},"permissions":...,"enabled":...}]}` 原子批量保存跨组件命令覆盖。`plugins` 以组件 ID 为键，值与单组件 GET 相同。没有命令的组件也会列出，`commands` 为空数组，已保存的覆盖仍保留。任一组件读取失败时，整个请求返回相应错误。

这两个 GET 的成功响应都带强 `ETag` 和 `Cache-Control: private, no-cache`。再次读取时用 `If-None-Match` 验证，正文未变时返回 `304`，变更后返回 `200`、新正文和新 `ETag`。

```json
{"plugins":{"demo":{"overrides":[],"commands":[],"shadows":[],"invalid_names":[]}}}
```

### 约束范围

命令策略（含插件作用域）只约束命令路由。事件仍按全局禁止、会话访问、配置文件插件开关与路由声明的权限判断。

### 返回字段

每条命令的 `declared_permission` 保存组件声明，`effective_permission` 表示应用覆盖后的条件。两者使用相同的递归 JSON 结构。`{"anyone":true}` 允许任何人，`{"user":"admin"}` 检查单个权限名。WebUI 按原分组把 `all.children` 显示为「且」，把 `any.children` 显示为「或」。例如下列声明要求用户同时拥有两项权限，生效条件允许其中任一项。

```json
{
  "declared_permission": {"all":{"children":[{"user":"admin"},{"user":"chat_admin"}]}},
  "effective_permission": {"any":{"children":[{"user":"admin"},{"user":"chat_admin"}]}}
}
```

顶层 `overrides` 单独列出各作用域的覆盖。读写 `permissions` 时，`null` 继承上层，`[]` 允许任何人，非空列表要求任一项。编辑覆盖时只提交对应作用域的覆盖值，保留原声明树。

命令策略查询始终为每条命令返回布尔字段 `dynamic_availability`，表示是否登记了 `AvailableWhen`。

命令查询的 `match` 为 `path`、`regex`、`keyword`、`startswith`、`endswith`、`fullmatch` 或 `raw`。正则路由附带 `regex`，文本匹配路由附带 `patterns`，启用忽略大小写时返回 `ignore_case: true`。

## 工具与托管操作策略

### 工具策略端点

`GET`/`PUT /api/v1/tools/policies`，支持单条或原子批量 `{"items":[…]}` 修改执行策略（`policy`: `allow`/`confirm`/`deny`/`inherit`）与全局用户权限限制（`permissions`: `null` 或合法权限名数组）。省略的字段保留现有值；`policy` 为 `inherit` 且 `permissions` 为 `null` 时删除覆盖。

`GET /api/v1/tools/policies` 列出在线及已提交休眠工具声明、当前代次托管操作和已保存覆盖，并返回 `permissions`、`declared_permission` 与 `effective_permission`。`permissions` 仅用于全局收紧（AND 叠加在组件自身声明之上，不会放宽组件代码声明的权限），要求触发调用的用户满足列表中任一项；设置了用户权限限制的工具拒绝无用户上下文的后台调用，并在发现与执行两端同时生效。使用 `GET`/`PUT` `/api/v1/profiles/default/tools` 读取或增量更新同一份全局执行策略，`inherit` 仅重置执行策略，保留全局 `permissions`。

### 校验与事务

默认配置文件 PUT 与全局批量入口共用条目校验和事务。默认配置文件请求中，同一全局键指定不同策略时，整批返回 400 / `INVALID_ARGUMENT`。其他配置文件分别保存工具与操作策略。

### 平台动作的 Agent 策略

Adapter 动作以提供方的组件 ID 为 `plugin_id`，以 `adapter.action/<限定动作名>` 为 `service`。目录从 Adapter 的冻结声明生成。同名动作的所有版本共用一条 `operation` 策略，目录显示各版本中最严格的副作用类别。执行时仍按请求指定的版本调用。

普通 Profile 写入示例：

```json
{"items":[{"operation":{"plugin_id":"alonabot-adapter-telegram","name":"adapter.action/telegram.get_chat"},"policy":"confirm"}]}
```

`default` 的策略写入全局覆盖；其他 Profile 的显式覆盖优先。未设置覆盖时，声明为只读的动作默认 `allow`，写入、破坏性和未标注副作用的动作默认 `deny`。同名动作有多个版本时，目录显示最严格的默认策略和全部版本声明的权限，执行时按实际版本判断。确认在可信父调用的当前会话发送，内容标记实际目标与参数；没有可确认的用户时拒绝执行。等待确认后 Core 复核策略，确认结果不能覆盖新禁用的动作。

动作可以声明触发用户须满足的权限，由 `declared_permission` 返回；旧版 Adapter 没有声明时不限制用户。声明与管理员设置的 `permissions` 须同时满足。`chat_admin` 等平台权限只在触发消息所在的会话内有效：目标是其他会话或账号时，只认 `user` 与 `admin`。

动作策略和权限声明只作用于 Agent，普通插件仍使用原本的实例、会话、声明和平台端校验。实例发现排除该 Agent 不能访问的动作；即便模型已加载定义，每次执行仍会重新检查。Adapter 未运行时目录没有当前声明，已设置的覆盖仍保留。替换不同组件 ID 的 Adapter 不自动将旧覆盖转移到新组件。

### 动态操作的持久化

动态操作同步在成功响应前写入 `plugin_operation`，卸载时随安装状态事务清理。管理策略目录中的 `default` 对未声明项返回 `unknown`，`override` 的 `inherit` 表示未设置覆盖；操作策略键在休眠与恢复过程中保持一致。

工具固定服务的协议见[工具服务](../../protocol/builtin-services.md#工具服务)，SDK 侧的确认用法见[每次操作都请求确认](https://alonabot.github.io/docs/advanced/tools#需要人工确认)。
