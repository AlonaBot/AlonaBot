# 日志摘要与详情

本页说明日志正文、控制台与文件格式、消息摘要、日志级别与日志端点，面向排查运行问题的运维者与维护日志代码的贡献者。
更新时机：日志格式、摘要规则或日志端点变化时。

日志正文的写法见[日志正文](../../../agent/standards/logging-output.md#日志正文)。正文已包含的错误在控制台只显示一次。

## 控制台与日志文件

Core 控制台在 INFO、DEBUG 隐去源码位置，WARN 及以上保留。如需查看完整的结构化字段、Trace、源码位置和错误，可读取日志文件或查询管理 API。

新写入的日志以 JSON 行保存完整记录（`time`、`level`、`source`、`message`、`attrs`、`trace_id`），另存稳定的 `record_id` 和可直接取得的 `span_id`，控制台格式与文件格式独立。历史查询同时读取既有文本记录和新 JSON 记录，保留来源、级别及 Trace 筛选。

`--log-format=json` 继续提供完整结构化 stderr。

INFO 记录接入、处理、发送及休眠唤醒摘要，内部事务与中间状态为 DEBUG；正文、模型输入输出、工具参数和凭据沿用现有保护规则。

### 回复修饰关联

运行期 `runtime/reply.sqlite` 只保存本次 Session 的回复修饰关联，启动时清理旧运行数据，Session 结束时删除对应行。

## 日志级别

用 `alonabot logs --level critical` 只看严重故障，或用 `alonabot run --log-level critical` 为本次启动提高全局输出阈值。

运行中用 `alonabot log-level global critical` 保存全局阈值，用 `alonabot log-level <组件 ID> critical` 单独设置来源。

## 日志端点

- `GET /api/v2/logs/recent`、`/stream`（SSE）、`/history?date=YYYY-MM-DD`，可筛选 `source`、`level`、`trace`
- `GET`/`PUT /api/v2/logs/levels` 用 `{"global":"info","sources":{}}` 部分更新
- `GET`/`PUT /api/v2/logs/message-content` 读写 `{"message_content":true}`

调用追踪的查询端点见[追踪查询与实时更新](traces.md)，采集与日志归属见[调用追踪](../../../agent/architecture/observability.md#调用追踪)。

## 消息摘要

消息摘要由 Core 统一生成，来源标签为 `Adpt:<adapter_id>/<instance_id>`。入站私聊显示 `private Alice(111) → hello`，群聊显示 `group 测试群(7890) · Alice(111) → hello`；话题附带 `thread <ID>`。

群名优先使用事件显示名，缺省时读取会话目录；缺少名称只显示 ID。出站成功以 `←` 显示会话与内容，失败以 WARN 保留原因；编辑、撤回、成员进出、回应和按钮点击也生成一行摘要。标准按钮点击载荷没有标签，摘要显示 `clicked button`。

### 正文开关与展示限制

`core_config.json` 的 `log.message_content` 默认为 `true`。`GET /api/v2/logs/message-content` 返回 `{"message_content":true}`；`PUT` 提交 `{"message_content":false}`，保存后立即生效，无需重启。缺少字段、null 或非布尔值返回 400。

关闭后文字和 Markdown 仅显示 `[text 23 chars]`（原文 rune 数），媒体占位保持不变。开启时全部文字共用 80 个 rune 的展示预算，超出显示 `…`；换行显示为 `⏎`，其他控制字符去除。

URL 和 data URL 显示为 `[url]`；媒体只显示 `[image]`、`[voice 3s]`、`[video]`、`[file name.pdf]`、`[buttons×2]`、`[reply]`、`[@name]`、`[forward×2]` 或 `[extension]`，省略媒体来源、base64、引用快照及扩展载荷。

## 启动日志

组件各启动路径统一记录一条 INFO：`Component alonabot-agent-official started (v0.4.0, PID 84820)`。代次、启动方式留在结构化字段，状态转换为 DEBUG。首次生成管理令牌时输出数据目录和令牌文件完整路径；后续启动显示管理地址与监听地址。

## Agent 执行记录

管理员用 `GET /api/v2/traces/{id}/executions` 查询一次调用，`id` 为 32 位十六进制 `trace_id`。沿用管理鉴权，按开始时间升序，同毫秒按入库顺序返回。没有事件时返回 `[]`；追踪关闭返回 412，追踪库不可用返回 503。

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

请求快照 `body.request` 和错误详情 `error` 仅在三项全开时保留。`status`、`error_code` 和回退原因等机器字段始终保留。Agent 须按组构造正文，避免跨组复制，移除凭据及媒体句柄。Core 按整个字段取舍，工具结果仅受工具开关控制；保留的正文只遮盖已知认证材料及 URL 凭据，保留普通查询参数与公网 IP。开关只影响新写入。当前阶段尚未启用执行记录的到期清理。
