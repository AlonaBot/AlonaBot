# 追踪查询与实时更新

本页说明调用追踪的查询端点、筛选、响应字段、分页、错误与实时更新，面向日志与追踪视图的客户端作者。
更新时机：追踪端点、响应字段、游标或错误语义变化时。

一条 Trace 记录一次入口触发的全部调用，其中每个步骤是一个 Span。数据的采集与保留见[调用追踪](../../../architecture/observability.md#调用追踪)。

| 端点 | 作用 |
| --- | --- |
| `GET /api/v1/logs/query` | [查询日志与 Trace 列表](#查询列表) |
| `GET /api/v1/traces/{id}` | [读取一条 Trace](#读取-trace) |
| `GET /api/v1/traces/{id}/spans` | [读取步骤](#读取步骤) |
| `GET /api/v1/traces/{id}/logs` | [读取关联的日志](#读取关联日志) |
| `GET /api/v1/traces/{id}/executions` | 读取 Agent 执行记录，见[Agent 执行记录](executions.md) |
| `GET /api/v1/logs/stream?format=trace` | [实时更新](#实时更新) |

以下约定适用于全部端点：

- 使用[管理认证](../access/authentication.md)，未认证时返回 401。
- 时间为带时区的 RFC3339，可以含纳秒。结束时间未知时为 `null`。
- `seq` 和 `snapshot_seq` 是十进制字符串。
- Trace 与 Span 的标识是完整的 32 位十六进制，不区分大小写。
- 未知或重复的单值参数、空值（`q` 除外）返回 400。

`/logs/recent`、`/logs/history` 和不带 `format=trace` 的 `/logs/stream` 使用[日志端点](logs.md#日志端点)的格式。

## 查询列表

`GET /api/v1/logs/query`

| 参数 | 缺省 | 说明 |
| --- | --- | --- |
| `view` | `trace` | `trace` 混排 Trace 摘要和没有归入 Trace 的日志；`raw` 只列原始日志 |
| `from`、`to` | 无界 | 时间范围，含 `from`，不含 `to` |
| `date` | 无 | Core 本地日期 `YYYY-MM-DD`，不能与 `from`、`to` 同用 |
| `source` | 全部 | 日志来源，精确匹配，可重复 |
| `instance_id` | 全部 | 平台账号，可重复 |
| `level` | 全部 | `debug`、`info`、`warn`、`error` 或 `critical`，可重复 |
| `q` | 无 | [关键字](#关键字搜索) |
| `trace_id`、`span_id` | 无 | 精确定位 |
| `root_category` | 全部 | Trace 的入口类别，可重复。指定后不返回没有归入 Trace 的日志 |
| `contains_category` | 无 | Trace 中必须有这一类别的步骤 |
| `hide_idle_jobs` | `false` | `trace` 视图不返回也不统计空跑的作业。新的空跑作业已不再入库，此参数用于排除旧记录 |
| `limit` | 50 | 上限为 `OPTIONS_PAGE` 生效值的十倍 |
| `cursor` | 无 | [分页游标](#分页) |

### 条件怎样组合

- 同一参数的多个值满足任一个即可，`source` 与 `instance_id` 之间也是如此。其他参数之间需要同时满足。
- Trace 按日志命中时，必须有**同一条**关联日志满足来源、级别、关键字、时间和步骤条件。
- 没有指定级别时，Trace 的入口来源也可以匹配 `source`，步骤的文字也可以匹配 `q`。
- 原始日志按记录时间筛选，Trace 按入口时间筛选。
- 自定义的日志级别归入不高于它的标准级别，原始日志保留实际的级别名。

### 关键字搜索

`q` 按字面匹配，不区分大小写。

| 对象 | 搜索的内容 |
| --- | --- |
| 日志 | 正文、结构化属性、原始记录和 Trace ID |
| Trace | 标题、ID、步骤的类别、操作名和名称 |
| Agent 执行记录 | 阶段、名称、目标模型、实际模型，以及每份上下文中最后一条用户消息 |

### 响应

```json
{
  "view": "raw",
  "rows": [
    {"log": {"record_id": "15cc549217c84266b1f62bf977fc4c20", "seq": "52", "time": "2026-12-07T20:02:20Z", "level": "ERROR", "source": "weather", "message": "The forecast request timed out.", "attrs": {}, "trace_id": "4d4828c170894774ae106f076d681e2b", "span_id": "5f46aa8e518043079f16b7f652d4adf1"}}
  ],
  "counts": {"logs": 1, "traces": 1, "logs_by_level": {"debug": 0, "info": 0, "warn": 0, "error": 1, "critical": 0}},
  "snapshot_seq": "54",
  "resume_cursor": "opaque-resume-cursor",
  "prev_cursor": null,
  "next_cursor": null,
  "capture": {"index": "ready", "write": "active", "has_gaps": false}
}
```

- `rows` 的每一项只有 `log` 或 `trace` 之一。
- `counts` 只在首屏返回。
- `snapshot_seq`、`resume_cursor` 和 `capture` 组成快照信息，其他端点也会返回。

日志的 `trace_id` 优先取自索引。索引中还没有时，显示日志文件中完整的 32 位编号，但这条日志仍单独列出，不归入 Trace。旧文本日志中的短编号留在 `attrs` 中。

### Trace 摘要

| 字段 | 说明 |
| --- | --- |
| `trace_id`、`root_span_id`、`root_category` | 标识与入口 |
| `title`、`source`、`status` | 标题、来源与状态 |
| `started_at`、`ended_at` | 起止时间 |
| `categories`、`span_count` | 出现过的步骤类别与步骤数 |
| `log_count`、`logs_by_level` | 关联日志的数量 |
| `partial_expired` | 一部分内容已过保留期 |
| `incomplete` | 已知采集不完整 |
| `idle` | 空跑的周期作业：运行中或已成功，没有关联日志，处理器中也没有调用任何步骤。之后写日志、调用步骤或失败时变为 `false` |
| `seq` | 更新序号 |

计数包括全部保留的内容，不受列表筛选影响。只由历史日志还原的 Trace，`root_span_id`、`root_category`、`status` 和 `ended_at` 为 `null`。

## 读取 Trace

`GET /api/v1/traces/{id}` 返回：

| 字段 | 说明 |
| --- | --- |
| `trace`、`root_span` | 摘要与入口步骤。入口已不存在或只有历史日志时，`root_span` 为 `null` |
| `event_id`、`event_type`、`observed_at`、`reason` | 触发它的事件 |
| `coverage` | `coverage.spans` 为 `observed`（Core 采集的调用）或 `logs_only`（由历史日志还原） |
| `gaps` | 采集缺口，包含 `reason`、`from`、`to`、`count`、`scope`，可能有 `trace_id`。数量未知时 `count` 为 `null` |
| `content_state` | 固定为 `disabled` |

`gaps` 与 `capture.has_gaps` 的范围相同：当前 Trace 的缺口，以及与它的时间重叠的全局缺口。

详情和下面的子端点读取全部保留的内容，不使用列表的筛选条件。

## 读取步骤

`GET /api/v1/traces/{id}/spans` 有两种用法：

| 用法 | 参数 | 返回 |
| --- | --- | --- |
| 逐层展开 | `parent_span_id`，省略时为第一层。可用 `limit`、`cursor` | `spans` 与前后游标 |
| 定位一个步骤 | 只传 `span_id` | `path`：从最早的可见祖先到该步骤；`missing_parent_span_id`：缺失的父步骤，没有时为 `null` |

第一层包含入口的子步骤，以及父步骤已经缺失的分支。两种用法都返回快照信息与 `content_state`。

### Span 字段

| 字段 | 说明 |
| --- | --- |
| `span_id`、`trace_id`、`parent_span_id` | 标识 |
| `category`、`operation`、`name`、`source`、`target` | 步骤做了什么 |
| `started_at`、`observed_at`、`ended_at` | 时间 |
| `status`、`reason`、`error_code` | 结果。错误码为公开的枚举名，没有时为 `null` |
| `partial`、`child_count`、`seq` | 是否不完整、当前保留的子步骤数与更新序号 |
| `attributes` | 按实际采集返回 `phase`、`matched_event_id`、`ack_count`、`receipt`，以及回执计数 `accepted`、`rejected`、`unknown`、`not_attempted` |

## 读取关联日志

`GET /api/v1/traces/{id}/logs` 缺省返回整个 Trace 的日志，可用 `limit` 和 `cursor` 分页。

用 `span_id` 只看一个步骤，此时可以用 `scope` 指定范围：`direct`（缺省）只取该步骤的日志，`subtree` 还包括它的后代。没有 `span_id` 时不能使用 `scope`。

## 分页

翻页时使用响应中的 `prev_cursor` 或 `next_cursor`，并重复相同的筛选条件和 `limit`。

- **排序**：原始日志和 `trace` 视图从新到旧，步骤按开始时间从旧到新。
- **成员固定**：后续页的成员和顺序以首屏为准，状态仍取最新。首屏之前已轮转的日志卷会跳过。
- **归入 Trace**：日志可能在之后才归入某个 Trace，`record_id` 不变。

游标是不透明的文本，Core 正常重启后仍可使用。追踪库重建、日志文件变短后需要重新定位时，游标过期。保留期清理只会结束已过期的页，不影响实时连接。

## 采集状态与错误

以下情况仍返回 200，客户端应提示用户：

| 字段 | 含义 | 客户端的处理 |
| --- | --- | --- |
| `capture.index` 为 `catching_up` | 索引还在追赶 | 显示已有内容，收到进度后刷新。`ready` 表示本次快照已包含扫描完的内容 |
| `capture.has_gaps` 或 `trace.incomplete` 为 `true` | 采集不完整 | 显示已知内容，用详情的 `gaps` 说明范围 |
| `trace.partial_expired` 为 `true` | 一部分已过保留期 | 显示剩余内容 |
| `capture.write` 为 `stopped` | 已停止写入 | 显示最后提交的内容 |

错误响应在通用格式之外带有 `reason`：

```json
{"code":"FAILED_PRECONDITION","safe_message":"cursor expired; reload the snapshot","reason":"cursor_expired"}
```

| 状态码 | `reason` | 客户端的处理 |
| --- | --- | --- |
| 400 `INVALID_ARGUMENT` | `invalid_parameter`、`invalid_cursor` | 修正参数，或使用该查询返回的游标 |
| 404 `NOT_FOUND` | `trace_not_found`、`span_not_found` | 对象没有保留的内容 |
| 409 `FAILED_PRECONDITION` | `cursor_expired` | 清空游标，重新取快照 |
| 412 `FAILED_PRECONDITION` | `trace_disabled` | 文件日志已关闭，可以继续使用日志端点 |
| 500 `INTERNAL` | `trace_read_failed` | 重试原请求 |
| 503 `UNAVAILABLE` | `index_catching_up`、`trace_store_unavailable` | 等待索引追赶或追踪库恢复后重试 |

## 实时更新

先查询首屏，再用它的 `resume_cursor` 建立 SSE 连接：

```text
GET /api/v1/logs/stream?format=trace&cursor=<resume_cursor>
```

`cursor` 与 `Last-Event-ID` 同时存在时使用后者，都省略时从当前位置开始。

| 事件 | 内容 |
| --- | --- |
| `ready` | 当前位置与 `capture` |
| `log`、`trace`、`span` | 与查询相同的对象，带 `seq` |
| `capture` | 采集状态。持久的缺口可能带 `seq` 和 `gap`，只有内存状态变化时可能没有 `id` |
| `reset` | `{"reason":"cursor_expired"}`，随后断开 |

客户端按以下规则处理：

- **更新**：按对象的 ID 更新，忽略 `seq` 不大于已应用值的事件。中间的版本可能被合并。
- **筛选**：实时流发送全部更新，是否符合当前筛选以列表查询为准。
- **日志归入 Trace**：`log` 事件沿用原来的 `record_id`，带有新的 `trace_id` 和 `span_id`。
- **内容过期**：仍有内容保留的 Trace 用 `trace` 事件更新 `partial_expired`。
- **`reset`**：重新查询首屏和已打开的详情，再用新的游标连接。
- **断开**：用最后应用的事件 `id` 重新连接。追踪库停止写入时，连接会结束，新连接返回 503。
