# 实时任务

本页说明实时任务的查询、取消和工具确认的处理，以及 Agent 需要实现的服务，面向管理客户端作者与 Agent 作者。
更新时机：实时任务端点、确认处理规则或 Agent 任务服务契约变化时。

三个端点都须通过管理认证，未认证时返回 401。

| 方法与路径 | 用途 |
| --- | --- |
| `GET /api/v1/execution/tasks` | [查询任务与待处理确认](#查询实时任务) |
| `POST /api/v1/execution/tasks/{run_id}/cancel` | [取消任务](#取消任务) |
| `POST /api/v1/execution/confirmations/{id}` | [允许或拒绝一条确认](#处理确认) |

## Agent 需要实现的服务

Core 从当前已安装且在线的 Agent 组件取得任务，不限定具体是哪个 Agent。Agent 用 SDK 注册两个 JSON RPC：

| 服务 | 注册路径 | 用途 |
| --- | --- | --- |
| `agent.tasks.list` | `/agent.tasks.list` | 返回当前任务快照 |
| `agent.tasks.cancel` | `/agent.tasks.cancel` | 取消指定任务 |

```go
p.RPC(rpc.JSON[In, Out]("/agent.tasks.list"))
```

请求和响应类型见 [`contracts/execution/tasks.go`](../../../../contracts/execution/tasks.go)，Schema 版本为 `1`。Core 把 JSON 放入 `pb.ServiceInvocation`，调用目标为 `svc.` 加服务名。其他组件能否调用这两个服务，由 Agent 在路由上声明的权限决定。

## 查询实时任务

`GET /api/v1/execution/tasks`

```json
{
  "agent_online": true,
  "tasks": [{
    "run_id": "run-1",
    "turn_id": "turn-1",
    "trace_id": "0123456789abcdef0123456789abcdef",
    "status": "running",
    "stage": "executing_tool",
    "profile_id": "default",
    "instance_id": "qq:main",
    "chat_id": "chat-1",
    "user_id": "user-1",
    "plugin_id": "example.plugin",
    "target_provider": "openai",
    "target_model": "gpt-5",
    "model": "gpt-5",
    "started_at_ms": 1797580800000,
    "updated_at_ms": 1797580800123,
    "summary": "正在执行工具"
  }],
  "confirmations": [{
    "id": "confirm-1",
    "trace_id": "0123456789abcdef0123456789abcdef",
    "started_at_ms": 1797580800000,
    "tool_name": "example.plugin/delete",
    "detail": "删除文件 /tmp/example.txt",
    "plugin_id": "example.plugin",
    "profile_id": "default",
    "instance_id": "qq:main",
    "chat_id": "chat-1",
    "user_id": "user-1"
  }]
}
```

- **`status`** 取 `running` 或 `queued`，排队的任务可带 `queue_position`。
- **`stage`** 取 `collecting`、`queued`、`waiting_model`、`executing_tool`、`waiting_confirmation`、`streaming` 或 `finishing`。
- **`trace_id`** 由 Core 按 `run_id` 从已保存的执行事件取得，与同一次调用的确认相同。追踪关闭、不可用或还没有事件时省略。
- **`detail`** 先脱敏再截断，平台上的确认消息使用同一份内容。

Agent 离线或没有实现 `agent.tasks.list` 时，仍返回 200：`agent_online` 为 `false`，`tasks` 为空，`confirmations` 照常返回。其他查询故障返回 `503 SERVICE_UNAVAILABLE`。

## 取消任务

`POST /api/v1/execution/tasks/{run_id}/cancel`

Core 向 `agent.tasks.cancel` 发送 `{"run_id":"run-1","operator":"admin"}`。成功响应：

```json
{"run_id":"run-1","status":"canceled","detail":"task canceled","operator":"admin","handled_at_ms":1797580800456}
```

任务已经结束时同样返回 200，`status` 为 `already_finished`。

| 状态码 | 原因 |
| --- | --- |
| 400 | `run_id` 为空 |
| 404 | Agent 返回 `not_found` |
| `503 SERVICE_UNAVAILABLE` | Agent 离线、服务未注册、Session 已替换或 RPC 失败 |

查询关联追踪和取消任务使用同一个 Agent Session。

## 处理确认

`POST /api/v1/execution/confirmations/{id}` 提交 `{"decision":"allow"}` 或 `{"decision":"deny"}`。成功响应：

```json
{"id":"confirm-1","decision":"allow","status":"allowed","operator":"admin","handled_at_ms":1797580800567}
```

其他取值或未知字段返回 400。

一条确认只会生效一次，管理端与平台按钮谁先处理就以谁为准。确认已经失效时返回 409：

```json
{"code":"CONFIRMATION_GONE","safe_message":"confirmation is no longer pending"}
```

失效原因包括：已超时、被 `core.tool.confirm.void` 作废、已由平台按钮处理、已由其他管理员处理。

## 审计记录

取消（无论成败）和处理成功的确认都写入一条 INFO 审计日志，包含操作人、动作、目标、结果和处理时间。

有关联追踪且追踪库可用时，同时追加一条[执行记录](executions.md)：`stage` 为 `run`（取消）或 `confirmation`（确认），操作人写在 `name`，结果写在 `status`。这条记录同样遵循[采集开关](executions.md#采集开关)，关闭 `capture_tools` 时省略 `body.result`。
