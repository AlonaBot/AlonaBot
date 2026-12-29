# 从 v0.7 升级到 v0.8

Core v0.8.0 继续使用组件协议 3 和 Admin API 3。升级前先检查使用 `Raw` 的插件、Agent 的访问名单以及直接读取管理 API 的客户端。

## 部署与回退

1. 停止 Core，备份完整数据目录和现用的程序、组件包。首次启动会将状态库中原有的组件字段覆盖迁移到配置方案。需要回退时，停止 Core，同时恢复升级前的程序和数据目录。
2. 替换 Core，更新 WebUI 和 Agent 到 v0.7.0。Docker 部署保留 `/data` 挂载。自定义 `entrypoint` 或脚本中写死的 `/alonabot` 改为 `alonabot` 或 `/opt/alonabot/alonabot`。检查容器内 Agent 的 `Shell` 权限，该工具可以读写挂载的数据目录。
3. 更新仍使用 Raw 的插件。旧二进制注册该路由时整个插件会启动失败。自维护插件按下表改写并重新构建。其他组件按各自的发行说明升级。
4. 在 WebUI 核对组件启用状态、配置方案的引用范围和平台动作权限。未设置执行策略的写入类动作默认关闭。要让 Agent 使用禁言等操作，请在对应配置文件的工具设置中逐项启用。

若 Agent 的 `llm_service_allowed_plugins` 或 `hook_allowed_plugins` 为受限名单（包括空列表），升级前请先核查已安装插件。新版本移除这两项限制，确认接受新的访问范围后再删除对应旧键。`conversation_service_enabled` 只控制用户聊天。详见 [Agent 配置](https://github.com/AlonaBot/alonabot-agent/blob/v0.7.0/docs/reference/zh-CN/configuration.md)。

## 组件源码

升级模块后运行 `go test ./...` 和 `alonabot check .`，用配套 CLI 重新打包。下表中的 `p` 是插件，`c` 是处理函数收到的上下文。

| 原写法 | v0.8 写法 |
| --- | --- |
| `p.Raw()`、`sub.Raw()` | `p.OnMessage()`、`sub.OnMessage()`。显式声明 `.Permission(...)` 和 `.Priority(...)`。跳过已消费的命令及文本匹配时加 `.Rule(rule.NotCommand())`。见[消息分发顺序](../concepts/events-routing.md#从-raw-迁移到-onmessage) |
| `p.AgentHook(hook.BeforeRequest, "notes")` | `p.BeforeAgentRequest().ID("notes")`。其他阶段见 [Agent 钩子](https://alonabot.github.io/docs/advanced/agent-hooks) |
| `p.AgentObserver(hook.AfterRun, "audit")` | `p.AfterAgentRun().ID("audit")` |
| `PreEvent`、`sdk.PreEventContext`、`sdk.AccountPreEventContext` | `BeforeEvent`、`sdk.BeforeEventContext`、`sdk.AccountBeforeEventContext` |
| `pubsub.Topic[T](name)`、`pubsub.Event[T]` | 用 `pubsub.New[T](name)` 声明主题，类型为 `pubsub.Topic[T]` |
| `agent.StepKind`、`agent.EventKind`、`message.SourceKind` | `agent.StepPhase`、`agent.EventName`、`message.EventSource`。常量和 JSON 值保持原样 |

## 配置方案与写入

使用 v0.7.0 SDK 的组件会拒绝加载 `default` 配置文件绑定的、带有效覆盖值的命名方案。请先升级对应组件或使用 v0.8.0 SDK 重新构建，再为 `default` 绑定此类方案。

同一组件的多个配置文件可以共用一个方案。更改方案字段会影响所有引用它的配置文件。只想改其中一个时，先复制方案，再为该配置文件绑定副本。删除方案后，引用它的配置文件会改用组件基础配置。

`p.Config()` 读取基础配置，`p.Config(c)` 读取当前调用的配置，`p.Config(presetID)` 按组件方案 ID 读取。`config.ProfileOverrides(c)` 仍按配置文件 ID 返回覆盖。使用过开发版 `p.UpdateConfig(cfg)` 的插件需要改用链式写入，每次调用 `Apply()` 才提交。

```go
// 示例字段 limit 在组件 Schema 中声明为可覆盖的整数。
err := p.UpdateConfig(c).Set("limit", 50).Apply()
```

`p.UpdateConfig(c)` 以当前调用绑定的方案为目标。命名方案只接收标有 `profile: true` 的字段。`Reset("limit")` 可清除该方案的覆盖，恢复继承基础值。未绑定命名方案时，写入目标为基础配置。全局字段始终写入基础配置。

用 `p.UpdateConfig().Set("limit", 50).Apply()` 直接更新基础配置时，字段须声明 `"reload": "hot"`，并在启动前注册 `p.OnConfigChanged`。需要重启的改动会返回 `FailedPrecondition`，请在管理界面保存并应用。详见[热更新示例](https://alonabot.github.io/docs/tutorial/config#热更新配置)。

## 管理客户端

- **升级前核对管理会话的使用范围。** 已登录的管理会话可以读取已保存的秘密，WebUI 打开表单时即取得原值，默认隐藏显示。即使旧配置中 `direct_secret_reveal` 为 `false`，这项变化也会生效。Core 按未知键忽略旧设置，可从 `core_config.json` 删除该键。
- 移除客户端对 `GET` 和 `PUT /api/v1/core/secret-reveal` 的调用。原有 [POST 读取端点](../reference/management/access/secrets.md)改用空请求体，浏览器继续携带管理 Cookie、`Origin` 和 `X-Alonabot-CSRF`。轮换管理令牌仍要提交当前令牌。
- `GET /api/v1/usage` 默认返回 `totals`。趋势查询传 `bucket`，分组查询传 `group_by`，例如 `?group_by=model,user`，从 `groups` 读取结果。旧版 WebUI 中的用量排行需要更新后才能正常显示。
- `GET /api/v1/profiles` 和 `alonabot profile list` 的输出移除了 `sessions`。`color` 可以为空或使用自定义值。组件查询配置文件的服务仍会返回会话数。
- `GET /api/v1/profiles/{id}/plugins` 仅返回 `plugin_id`、`enabled` 和 `preset_id`。原先的 `fields` 改从 `GET /api/v1/plugins/{plugin_id}/config` 的 Schema 中提取标记为 `profile: true` 的字段。查询 `overrides` 和 `invalid` 使用 `GET /api/v1/plugins/{plugin_id}/presets`。修改配置文件中的组件绑定时提交 `preset_id`。修改共享方案前，先检查 `profile_ids`。详见[配置文件与会话访问](../reference/management/conversations/profiles.md)。
- `GET /api/v1/plugins/{id}/sleep-policy` 对独立运行的开发组件返回 `development`，请更新原来判断 `in_process` 的逻辑。

## 处理部分写入

同时修改全局字段和方案字段时，Core 先保存基础配置，再更新方案。若 `errors.As` 匹配到 `*config.SyncError`，请用 `ChangedPaths` 核对已经提交的字段，再决定是否重试。`Revision` 是基础配置的修订号，仅修改方案时保持不变。
