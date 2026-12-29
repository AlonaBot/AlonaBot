# 日志摘要与详情

本页说明日志正文、控制台与文件格式、消息摘要、日志级别与日志端点，面向排查运行问题的运维者与维护日志代码的贡献者。
更新时机：日志格式、摘要规则或日志端点变化时。

日志正文的写法见[日志正文](../../../standards/logging-output.md#日志正文)。正文已包含的错误在控制台只显示一次。

## 控制台与日志文件

Core 控制台在 INFO、DEBUG 隐去源码位置，WARN 及以上保留。如需查看完整的结构化字段、Trace、源码位置和错误，可读取日志文件或查询管理 API。

新写入的日志以 JSON 行保存完整记录（`time`、`level`、`source`、`message`、`attrs`、`trace_id`），另存稳定的 `record_id` 和可直接取得的 `span_id`，控制台格式与文件格式独立。历史查询同时读取既有文本记录和新 JSON 记录，保留来源、级别及 Trace 筛选。

`--log-format=json` 继续提供完整结构化 stderr。

INFO 记录接入、处理、发送及休眠唤醒摘要，内部事务与中间状态为 DEBUG；正文、模型输入输出、工具参数和凭据沿用现有保护规则。

实例注册后，搜索 `平台/实例名` 可查看账号 ID、平台返回的显示名和用户名。等待反向连接时，启动记录会注明等待原因，连接成功后再记录 `connected`。

### 回复修饰关联

运行期 `runtime/reply.sqlite` 只保存本次 Session 的回复修饰关联，启动时清理旧运行数据，Session 结束时删除对应行。

## 日志级别

用 `alonabot logs --level critical` 只看严重故障，或用 `alonabot run --log-level critical` 为本次启动提高全局输出阈值。

运行中用 `alonabot logs level global critical` 保存全局阈值，用 `alonabot logs level <组件 ID> critical` 单独设置来源。

## 日志端点

- `GET /api/v1/logs/recent`、`/stream`（SSE）、`/history?date=YYYY-MM-DD`，可筛选 `source`、`level`、`trace`
- 跨日查询用 `GET /api/v1/logs/history?from=2026-12-20&to=2026-12-22`，按 Core 本机日期包含首尾两天，跳过缺少日志的日期，按记录时间升序返回。可沿用 `source`、`level`、`trace` 筛选。日期须为 `YYYY-MM-DD`。混用 `date` 和范围、缺少起止日期、格式错误或 `from` 晚于 `to` 时返回 400。
- `GET`/`PUT /api/v1/logs/levels` 用 `{"global":"info","sources":{}}` 部分更新
- `GET`/`PUT /api/v1/logs/message-content` 读写 `{"message_content":true}`

调用追踪的查询端点见[追踪查询与实时更新](traces.md)，采集与日志归属见[调用追踪](../../../architecture/observability.md#调用追踪)。

## 消息摘要

消息摘要由 Core 统一生成，来源标签为 `Adpt:<adapter_id>/<instance_id>`。入站私聊显示 `private Alice(111) → hello`，群聊显示 `group 测试群(7890) · Alice(111) → hello`；话题附带 `thread <ID>`。

群名优先使用事件显示名，缺省时读取会话目录；缺少名称只显示 ID。出站成功以 `←` 显示会话与内容，失败以 WARN 保留原因；编辑、撤回、成员进出、回应和按钮点击也生成一行摘要。出站摘要标明调用插件和回执提供的消息 ID。插件按钮解析成功后显示点击者所在会话、原消息 ID（平台有提供时）、插件、动作和路由 ID。工具确认单独记录最终允许或拒绝的工具。`onebot11.notice` 通用通知摘要使用 DEBUG，事件仍正常派发。

### 正文开关与展示限制

`core_config.json` 的 `log.message_content` 默认为 `true`。`GET /api/v1/logs/message-content` 返回 `{"message_content":true}`；`PUT` 提交 `{"message_content":false}`，保存后立即生效，无需重启。缺少字段、null 或非布尔值返回 400。

关闭后文字和 Markdown 仅显示 `[text 23 chars]`（原文 rune 数），媒体占位保持不变。开启时全部文字共用 80 个 rune 的展示预算，超出显示 `…`；换行显示为 `⏎`，其他控制字符去除。

URL 和 data URL 显示为 `[url]`；媒体只显示 `[image]`、`[voice 3s]`、`[video]`、`[file name.pdf]`、`[buttons×2]`、`[reply]`、`[@name]`、`[forward×2]` 或 `[extension telegram.html]`，省略媒体来源、base64、引用快照及扩展载荷。开启正文时按钮标签与文字共用展示预算，例如 `[buttons×2 订阅 设置]`。按钮地址、回调值和令牌始终省略。

SDK 受管 SQLite 的慢查询摘要显示耗时、200ms 阈值及可用的行数，失败摘要显示耗时和错误。展开 `attrs.trace` 可查看参数化 SQL。

## 启动日志

组件各启动路径统一记录一条 INFO：`Component alonabot-agent-official started (v0.4.0, PID 84820)`。代次、启动方式留在结构化字段，状态转换为 DEBUG。首次生成管理令牌时输出数据目录和令牌文件完整路径；后续启动显示管理地址与监听地址。

## Agent 执行记录

管理员用 `GET /api/v1/traces/{id}/executions` 查询一次调用，`id` 为 32 位十六进制 `trace_id`。沿用管理鉴权，按开始时间升序，同毫秒按入库顺序返回。没有事件时返回 `[]`；追踪关闭返回 412，追踪库不可用返回 503。

```json
[{"id":"req-1","run_id":"run-1","stage":"model","status":"failed","started_at_ms":1797580800000,"duration_ms":210,"error_code":"rate_limited","attempt":{"target_provider":"p","target_model":"a","provider":"p","model":"a","key_id":"key-1","http_status":429,"rate_limited":true,"cooldown_ms":30000}},{"id":"req-2","run_id":"run-1","stage":"model","status":"succeeded","started_at_ms":1797580800210,"duration_ms":830,"attempt":{"target_provider":"p","target_model":"a","provider":"q","model":"b","key_id":"key-2","rate_limited":false,"fallback_reason":"rate_limited","first_delta_ms":120,"input_tokens":90,"output_tokens":12,"cache_read_tokens":0},"body":{"response":"完成"}}]
```

### 官方 Agent 写入

[Go 契约](../../../../contracts/execution/report.go)使用 `rpc.JSON[execution.Report, execution.Receipt](execution.Service).Call(ctx, report)`，目标 `core.agent.execution`，JSON Schema v1，成功返回 `{}`。调用方须为当前激活且安装角色为 Agent 的 `alonabot-agent-official` Session。必须在 Core 父调用结束前沿用其上下文上报，缺少有效父调用返回 `FAILED_PRECONDITION`。Core 从父调用继承追踪 ID、用户、会话和直接调用插件；后台插件无请求者。独立 `llm.Generate` 和 `agent.Run` 也分配 `run_id`，可省略 `turn_id`。

每个事件使用全局唯一 `id`，重发沿用原值，首次写入生效。重发时，Core 核对归属和除正文外的全部字段，任一不符返回 `ALREADY_EXISTS`；一致时可补写缺失详情，采集开关导致的正文差异不参与比较。`id`、`run_id`、`turn_id`、`status`、`error_code` 和 `fallback_reason` 使用 ASCII 字母、数字或 `_.:-`。`started_at_ms` 为 Unix 毫秒，时长与延迟均为非负毫秒。`stage` 取 `queue`、`context`、`model`、`tool`、`confirmation`、`delivery`、`run`；`name` 对应工具名、确认 ID 或投递分段 ID；名称、供应商和模型含凭据时拒绝上报。`status` 使用机器码，例如 `queued`、`running`、`waiting_confirmation`、`succeeded`、`failed`、`silent`、`canceled`、`executed`、`skipped`、`unknown`、`partial`。状态变化另发事件。

每次实际发出的上游请求结束或中断时发一条 `model`，仅该阶段携带 `attempt`，`id` 使用本次请求的全局 ID。`key_id` 只传 `key-` 加十进制序号。`fallback_reason` 描述进入本次尝试的原因。用量字段独立可缺，零保留；推理已计入输出，缓存读写已计入输入。SDK `llm.Response` 和 `agent.RunResult` 同义；汇总某项时须每次请求均已报告该项。状态库先保存用量，再写追踪库，文件日志关闭时仅保存用量。

### 写入前过滤

`core_config.json` 的 `log` 下三个布尔值默认均为 `true`，全部设为 `false` 即仅记录执行信息。普通日志继续使用 `message_content`。

- `capture_context`：`body.context`，含输入、历史（含旧回复和旧工具结果）、系统提示词、人格和插件注入。
- `capture_response`：`body.response`、`reasoning` 和完整候选 `candidate`。
- `capture_tools`：`body.arguments`、工具结果 `result`、投递正文 `delivery`、已确认正文 `confirmed` 和顶层 `preview`（标准 Base64 副本）。

请求快照 `body.request` 和错误详情 `error` 仅在三项全开时保留。`status`、`error_code` 和回退原因等机器字段始终保留。Agent 须按组构造正文，避免跨组复制，移除凭据及媒体句柄。Core 按整个字段取舍，工具结果仅受工具开关控制；保留的正文只遮盖已知认证材料及 URL 凭据，保留普通查询参数与公网 IP。开关只影响新写入。

### 执行记录设置

`GET /api/v1/logs/execution-settings` 返回 `core_config.json` 中 `log` 下的六项设置。默认响应：

```json
{
  "capture_context": true,
  "capture_response": true,
  "capture_tools": true,
  "execution_max_age_days": 30,
  "body_max_age_days": 7,
  "preview_max_age_days": 7
}
```

`PUT /api/v1/logs/execution-settings` 接受其中一项或多项，未提交的字段保持原值。成功返回更新后的完整对象。例如提交 `{"capture_context":false,"body_max_age_days":3}`，新事件立即停止采集上下文，并立即按 3 天清理正文。已清理的内容无法恢复。空对象、未知字段、`null`、非布尔开关或非正整数天数返回 400，整次更新不写入。

### 保留期

`core_config.json` 的 `log` 下三项天数均为正整数，经管理接口修改后立即生效，直接改文件则在重启后生效：`execution_max_age_days`（执行信息，默认 30）、`body_max_age_days`（正文，默认 7）、`preview_max_age_days`（媒体预览，默认 7）。按 Core 本地日期分批清理；正文和预览到期后只清空内容，执行信息到期后删除整条，同时删除其正文和预览。清完到期数据后，若追踪库有效页仍超出 `log.file.max_total`，先按时间从旧到新分批清空正文和预览，每批后重新计算占用。内容清完仍超预算时，最旧的执行信息与其他可回收的追踪数据一起分批删除。模型用量不受影响。

## 用量统计

`GET /api/v1/usage` 按请求开始时间升序扫描一次，从同一快照返回总计（`totals`），并按 `trend` / `bucket` 参数返回可选时间趋势（`trend`）、按 `group_by`（支持 `model`、`user`、`chat`、`plugin`、`key` 逗号组合）返回所需维度的分组统计（`groups`）。数据来自状态库，关闭文件日志后仍可查询。

| 参数 | 说明 |
| --- | --- |
| `from`、`to` | 必填，Unix 毫秒，包含 `from`、不含 `to` |
| `bucket` | 必填，`hour`、`day` 或 `month` |
| `timezone` | IANA 时区名，缺省为 Core 本地时区；按当地整点、零点或自然月分段 |
| `instance`、`user`、`chat`、`plugin`、`provider`、`model` | 可选，精确筛选 |

```json
{"totals":{"requests":2,"succeeded":1,"fallbacks":1,"rate_limited":1,"cooldowns":1,"first_delta_ms":40,"first_delta_samples":1,"duration_ms":30,"duration_samples":2,
  "tokens":{"input":10,"output":0,"reasoning":0,"cache_read":0,"cache_write":0,"input_reported":1,"output_reported":0,"reasoning_reported":0,"cache_read_reported":0,"cache_write_reported":0}},
 "trend":[{"from":1797580800000,"to":1797584400000,"requests":2}],
 "models":[{"provider":"p","model":"m","requests":2}],
 "users":[{"instance_id":"one","user_id":"1","requests":2}],
 "chats":[{"instance_id":"one","chat_id":"9","requests":2}],
 "plugins":[{"plugin_id":"example","requests":2}],
 "keys":[{"provider":"p","key_id":"key-1","requests":2}]}
```

`trend` 和各排行的每一项都带有与 `totals` 相同的统计字段，示例只保留 `requests`。`trend` 覆盖整个查询区间，空桶的 `requests` 为 0；夏令时回拨时重复的小时按 Unix 毫秒区分，跳过的日期不生成桶。无分组时返回 `[]`。排行按请求数降序，包含全部分组；后台任务没有用户或会话时省略对应 ID。`first_delta_ms` 和 `duration_ms` 是平均值，样本数分别为 `first_delta_samples`、`duration_samples`，没有样本时平均值为 `null`。`cooldowns` 统计报告 `cooldown_ms` 的请求数。成功率、回退率分别用 `succeeded`、`fallbacks` 除以 `requests`，空桶不计算比率。`models` 按实际处理请求的模型统计，失败请求计入 `requests`。推理属于输出，缓存读写属于输入，不要与总量相加；`*_reported` 是上游报告了该项的请求数，小于 `requests` 时合计不完整。

在任已安装组件均可用 `core.agent.usage`（[契约](../../../../contracts/execution/usage.go)）在活跃父调用内查询请求者本人用量。请求只接受 `from_ms` 和 `to_ms`，时间区间同上；响应为 `requests`、`tokens` 和按实际供应商、模型分组的 `models`。用户与平台实例取自 Core 持有的父调用，没有请求者时返回 `FAILED_PRECONDITION`。

## 实时任务管理

管理端在认证路由下提供三组接口。Agent 的实时任务 JSON RPC 契约定义在 [`contracts/execution/tasks.go`](../../../../contracts/execution/tasks.go)，Schema 版本为 `1`；Core 动态通过当前在任的任意 `RoleAgent` Session 调用，SDK 使用 `p.RPC(rpc.JSON[In, Out]("/agent.tasks.list"))` 或 `/agent.tasks.cancel` 注册，Core 将 JSON 放入 `pb.ServiceInvocation`，目标为 `svc.` 加服务名。跨组件访问由目标服务自身的路由权限声明控制，Broker 不再做硬编码拦截。三个接口未认证均返回 `401`。

### 查询实时任务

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

任务的 `trace_id` 由 Core 按 `run_id` 从已保存的执行事件取得，与同一次调用的确认项相同。追踪关闭、不可用或尚无事件时省略。

Agent 离线或尚未实现 `agent.tasks.list` 时返回 `200`、`agent_online: false`、空 `tasks`，Core 内存中的 `confirmations` 仍照常返回。其他查询故障返回 `503 SERVICE_UNAVAILABLE`。平台和管理端共用先脱敏再截断的确认详情。

### 取消任务

`POST /api/v1/execution/tasks/{run_id}/cancel`

成功响应：

```json
{"run_id":"run-1","status":"canceled","detail":"task canceled","operator":"admin","handled_at_ms":1797580800456}
```

Core 向 `agent.tasks.cancel` 发送 `{"run_id":"run-1","operator":"admin"}`。`400` 表示 `run_id` 为空，`404` 表示 Agent 返回 `not_found`，`503 SERVICE_UNAVAILABLE` 表示 Agent 离线、服务未注册、Session 已替换或 RPC 失败。查询关联追踪和取消固定在同一 Session。成功和失败结果均以结构化 INFO 审计日志记录；有关联追踪时追加 `stage: run` 的不可变执行事件。操作人写在 `name`，结果写在 `status`。取消和确认事件均遵循执行采集设置，关闭 `capture_tools` 时省略 `body.result`。

### 处理确认

`POST /api/v1/execution/confirmations/{id}`

请求：

```json
{"decision":"allow"}
```

成功响应：

```json
{"id":"confirm-1","decision":"allow","status":"allowed","operator":"admin","handled_at_ms":1797580800567}
```

`decision` 只接受 `allow` 或 `deny`，未知字段和非法值返回 `400`。确认已超时、被 `core.tool.confirm.void` 作废、被平台按钮处理或已被其他管理员处理时返回 `409`：

```json
{"code":"CONFIRMATION_GONE","safe_message":"confirmation is no longer pending"}
```

管理端处理与平台按钮共用确认锁，先从待处理表中移除再交付结果，因此一条确认只会生效一次。操作人、动作、目标、结果和处理时间进入结构化审计日志；存在 `trace_id` 且追踪库可用时，同时写入 `stage` 为 `confirmation` 的执行事件。
