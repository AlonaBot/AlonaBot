# Agent 执行记录

本页说明 Agent 执行记录的查询、上报契约、正文采集开关和保留期，面向排查 Agent 行为的管理员、管理客户端作者与上报记录的组件作者。
更新时机：执行记录的查询端点、上报字段、采集开关或保留规则变化时。

执行记录保存一次 Agent 运行中的每个步骤，例如排队、模型请求、工具调用和投递。它保存在追踪库中，按 `trace_id` 关联[调用追踪](traces.md)。

## 查询执行记录

`GET /api/v1/traces/{id}/executions` 返回一次调用的全部事件，`id` 为 32 位十六进制 `trace_id`，须通过管理认证。

事件按开始时间升序排列，同一毫秒内按写入顺序排列。

| 结果 | 响应 |
| --- | --- |
| 没有事件 | `[]` |
| 追踪关闭 | 412 |
| 追踪库不可用 | 503 |

下例中，第一次模型请求被限流，第二次换用其他供应商后成功：

```json
[
  {
    "id": "req-1",
    "run_id": "run-1",
    "stage": "model",
    "status": "failed",
    "started_at_ms": 1797580800000,
    "duration_ms": 210,
    "error_code": "rate_limited",
    "attempt": {
      "target_provider": "p",
      "target_model": "a",
      "provider": "p",
      "model": "a",
      "key_id": "key-1",
      "http_status": 429,
      "rate_limited": true,
      "cooldown_ms": 30000
    }
  },
  {
    "id": "req-2",
    "run_id": "run-1",
    "stage": "model",
    "status": "succeeded",
    "started_at_ms": 1797580800210,
    "duration_ms": 830,
    "attempt": {
      "target_provider": "p",
      "target_model": "a",
      "provider": "q",
      "model": "b",
      "key_id": "key-2",
      "rate_limited": false,
      "fallback_reason": "rate_limited",
      "first_delta_ms": 120,
      "input_tokens": 90,
      "output_tokens": 12,
      "cache_read_tokens": 0
    },
    "body": {"response": "完成"}
  }
]
```

## 组件上报

组件调用固定服务 `core.agent.execution` 上报事件，使用 JSON Schema v1，成功返回 `{}`。字段定义见 [Go 契约](../../../../contracts/execution/report.go)：

```go
rpc.JSON[execution.Report, execution.Receipt](execution.Service).Call(ctx, report)
```

### 调用条件

任何已安装且当前 Session 活跃的组件都可以上报，不限于官方 Agent。

- **在父调用结束前上报**，并沿用它的上下文。Core 从父调用取得追踪 ID、用户、会话和直接调用插件；后台插件没有请求者。
- **`run_id` 必填，`turn_id` 可省略**。独立的 `llm.Generate` 和 `agent.Run` 也会分配 `run_id`。

| 错误码 | 原因 |
| --- | --- |
| `PERMISSION_DENIED` | 调用方不是已安装组件的当前 Session |
| `FAILED_PRECONDITION` | 没有活跃的父调用或追踪 ID |
| `INVALID_ARGUMENT` | Schema 不符，或字段不满足[字段规则](#字段规则) |
| `ALREADY_EXISTS` | 事件 `id` 已用于不同的事件 |

### 字段规则

- **机器码**：`id`、`run_id`、`turn_id`、`status`、`error_code` 和 `fallback_reason` 只能包含 ASCII 字母、数字和 `_.:-`。
- **时间**：`started_at_ms` 为 Unix 毫秒，时长与延迟均为非负毫秒。
- **`stage`**：取 `queue`、`context`、`model`、`tool`、`confirmation`、`delivery` 或 `run`。
- **`name`**：对应工具名、确认 ID 或投递分段 ID。
- **凭据**：`name`、供应商或模型名中含有凭据时，整条上报被拒绝。

`status` 常用值为 `queued`、`running`、`waiting_confirmation`、`succeeded`、`failed`、`silent`、`canceled`、`executed`、`skipped`、`unknown` 和 `partial`。

### 重发与状态变化

事件写入后不再修改。

- **重发**使用原来的 `id`。归属和正文以外的字段都与首次一致时返回成功，并保留首次写入的正文；任一不同则返回 `ALREADY_EXISTS`。
- **状态变化**使用新的 `id` 另发一条事件。

### 模型请求

每个实际发出的上游请求在结束或中断时上报一条 `model` 事件，`id` 使用该请求的全局 ID。只有这个阶段携带 `attempt`。

- **`key_id`** 只传 `key-` 加十进制序号，不传密钥。
- **`fallback_reason`** 说明为什么进入本次尝试。
- **用量字段**各自可以缺省：缺省表示上游没有报告，`0` 表示报告为零。
- **推理**已计入输出，**缓存读写**已计入输入，不要重复相加。SDK 的 `llm.Response` 和 `agent.RunResult` 含义相同；汇总某一项时，每次请求都报告了该项，合计才完整。

Core 先把用量写入状态库，再把事件写入追踪库。关闭文件日志后只保存用量，见[用量统计](usage.md)。

## 采集开关

`core_config.json` 的 `log` 下有三个开关，默认都为 `true`。全部设为 `false` 时，只保留不含正文的执行信息。

| 开关 | 控制的字段 |
| --- | --- |
| `capture_context` | `body.context`：输入、历史（含旧回复和旧工具结果）、系统提示词、人格和插件注入 |
| `capture_response` | `body.response`、`body.reasoning` 和完整候选 `body.candidate` |
| `capture_tools` | `body.arguments`、工具结果 `body.result`、投递正文 `body.delivery`、已确认正文 `body.confirmed`，以及顶层 `preview`（标准 Base64 的媒体副本） |
| 三项全部开启 | 请求快照 `body.request` 和错误详情 `body.error` |

- **始终保留**：`status`、`error_code` 和 `fallback_reason` 等机器字段。
- **按字段取舍**：Core 整个保留或整个丢弃一个字段。上报方须把正文放进对应的字段，不要跨组复制，并先移除凭据和媒体句柄。
- **脱敏范围**：保留的正文只遮盖已知认证材料和 URL 凭据，普通查询参数和公网 IP 原样保存。
- **只影响新写入的事件**，已保存的正文不变。

普通日志中的消息文字由另一个开关控制，见[正文开关](logs.md#正文开关)。

## 读写设置

`GET /api/v1/logs/execution-settings` 返回三个采集开关和三项保留天数。默认响应：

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

`PUT` 提交其中一项或多项，未提交的字段保持原值，成功返回更新后的完整对象。修改立即生效：提交 `{"capture_context":false,"body_max_age_days":3}` 后，新事件不再采集上下文，超过 3 天的正文随即清理。**已清理的内容无法恢复。**

空对象、未知字段、`null`、非布尔开关或非正整数天数返回 400，整次更新不写入。直接编辑 `core_config.json` 则在 Core 重启后生效。

## 保留期

| 设置（`log` 下） | 默认天数 | 到期后 |
| --- | --- | --- |
| `execution_max_age_days` | 30 | 删除整条事件，包括正文和预览 |
| `body_max_age_days` | 7 | 清空正文，保留执行信息 |
| `preview_max_age_days` | 7 | 清空媒体预览，保留执行信息 |

天数按 Core 本地日期计算，分批清理。

清完到期数据后，追踪库的有效页仍超出 `log.file.max_total` 时，Core 继续按从旧到新的顺序释放空间，每批之后重新计算占用：

1. 清空正文和预览。
2. 仍然超出时，删除最旧的执行信息和其他可回收的追踪数据。

模型用量保存在状态库，不受以上清理影响。
