# 追踪查询与实时更新

本页说明调用追踪的查询端点、筛选与分页、Trace 与 Span 字段、采集状态与错误及 SSE 续传，面向日志与追踪视图的客户端作者。
更新时机：追踪端点、响应字段、游标或错误语义变化时。

追踪数据的采集与保留见[调用追踪](../../../agent/architecture/observability.md#调用追踪)。

## 认证与格式

调用以下接口须通过相同的管理认证。时间为带时区的 RFC3339，可含纳秒。响应中的 seq、snapshot_seq 是十进制字符串。结束时间未知时为 null。recent、history 和未选择 format=trace 的 stream 使用[日志端点](logs.md#日志端点)的请求和响应格式。

## `GET /api/v1/logs/query`

- 参数：view、from、to、date、source、instance_id、level、q、trace_id、span_id、root_category、contains_category、hide_idle_jobs、limit、cursor。
- 200 响应：view、rows、首屏 counts、快照与前后游标。rows 的元素各有一个 log 或 trace。

## `GET /api/v1/traces/{id}`

- 参数：id 为完整 Trace ID。
- 200 响应：trace、root_span、event_id、event_type、observed_at、reason、coverage、gaps、content_state 与快照。根已缺失或历史只有日志时 root_span 为 null。

## `GET /api/v1/traces/{id}/spans`

- 参数：默认第一层。parent_span_id 列出直接孩子，接受 limit、cursor。也可只传 span_id 定位步骤。
- 200 响应：分页模式返回 spans 与前后游标；定位模式返回 path 与 missing_parent_span_id。两种模式均返回快照与 content_state。

## `GET /api/v1/traces/{id}/logs`

- 参数：缺省整个 Trace。span_id 选定一个步骤，scope=direct 取直接日志、scope=subtree 取该步与保留父子边可达的后代。scope 依赖 span_id，缺省 direct。接受 limit、cursor。
- 200 响应：logs、快照及前后游标。

## `GET /api/v1/logs/stream?format=trace`

- 参数：cursor 或 Last-Event-ID。两者皆有时以后者为准，省略时从当前水位开始。
- 200 响应：text/event-stream。事件见下。

## Trace 与 Span 标识

Trace/Span 标识是完整的 32 位十六进制，接受大小写。Trace 详情和其子端点读取完整保留范围，主列表筛选不传给详情。树的第一层显示根的孩子和断父分支；步骤定位返回从最老的可见祖先到所选步骤的 path，缺失父 ID 为 null 或实际缺失的 ID。content_state 固定 disabled。

## 主列表筛选

- view 默认 trace，另可选 raw。trace 视图混排 Trace 摘要和未分组日志。
- from、to 分别默认无界，含 from、不含 to；date=YYYY-MM-DD 指 Core 本地日，与 from/to 互斥。原始日志按记录时间，Trace 按入口时间筛选。
- source 与 instance_id 均可重复，各自及二者之间取 OR。source 精确匹配组件日志来源，instance_id 匹配平台账号标签。未指定时读取全部来源。
- level 可重复，支持 debug、info、warn、error、critical，默认全部。ERROR 与 CRITICAL 分开。自定义 slog 级别按相邻标准级别的下界归类；原始日志保留实际级别名。
- q 对字面子串做不区分大小写匹配，日志查正文、结构化属性、原始记录和索引中的 Trace ID，Trace 另查固定标题、ID、步骤类别、操作名和步骤名称。还查执行记录的阶段、名称、目标模型、实际模型及每份保留上下文中最后一条用户消息的文本。trace_id、span_id 按可信索引精确定位。root_category 筛入口，可重复并取 OR；指定后只返回入口类别匹配的 Trace 及其日志，不含未分组日志。contains_category 要求有对应类别的保留步骤。
- hide_idle_jobs 默认 false，设为 true 时 trace 视图不返回 idle 为 true 的 Trace，counts.traces 也不计入。raw 视图不受影响。新的空跑作业不再入库，该参数用于排除尚未清理的旧记录。
- 不同维度取 AND。Trace 按日志命中时，同一条关联日志须满足指定的来源、级别、关键词、时间窗及步骤条件。未指定级别时也可用固定 Trace 入口来源匹配 source、调用或步骤文字匹配 q。账号来源由关联日志证明。
- limit 缺省 50，上限为生效的 OPTIONS_PAGE 的十倍。下一页使用 prev_cursor 或 next_cursor，重复相同筛选和有效 limit。首屏 counts 分别报告 logs、traces、logs_by_level；后续页省略 counts。

## 首屏响应

下面示例展示原始日志的首屏。追踪视图也有相同的 counts 和游标字段；其已分组行以 trace 替代 log。快照由 snapshot_seq、resume_cursor 和 capture 组成。

Core 日志优先展示索引中的 `trace_id`。索引尚无编号时，日志行可展示文件中完整的 32 位十六进制编号，仍作为独立日志列出。文本格式历史日志的短编号保留在属性里。Trace 分组和步骤关联使用可信索引。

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

## Trace 摘要

Trace 摘要带 trace_id、root_span_id、root_category、title、source、started_at、ended_at、status、categories、span_count、log_count、logs_by_level、partial_expired、incomplete、idle、seq。摘要计数始终取完整保留范围。idle 表示空跑的周期作业：状态为 running 或 succeeded，没有关联日志，处理器内也没有调用任何步骤。作业随后写日志、调用步骤或失败时变为 false。

历史仅日志的分组保持 root_span_id、root_category、status、ended_at 为 null。

## Span 字段

Span 带 span_id、trace_id、parent_span_id、category、operation、name、source、target、started_at、observed_at、ended_at、status、reason、error_code、partial、attributes、child_count、seq。子节点数为当前保留值；错误码为公开枚举名，缺失值为 null。

## 采集范围与缺口

详情的 capture.has_gaps 与摘要中的 gaps 使用相同范围，只包含当前 Trace 的缺口及与其观测时间重叠的全局缺口。详情的 coverage.spans 为 observed 或 logs_only，分别表示 Core 采集的调用和仅由历史日志还原的分组。

## 步骤属性与缺口字段

Span 的 attributes 按实际采集返回 phase、matched_event_id、ack_count、receipt 及 accepted、rejected、unknown、not_attempted 四类回执计数。gaps 列出 reason、from、to、count、scope，可能带 trace_id；未知计数为 null。

## 排序与分页快照

原始日志沿本地日、卷号与偏移倒序，追踪视图按入口或记录时间倒序，步骤按开始时间正序。首屏水位冻结后续页的新成员和顺序，最新状态仍可读取。首屏计数和正文使用同一批已打开的日志卷，卷在快照前已轮转时会跳过。

晚到关联可使普通行并入 Trace，并在后续事件中以原 record_id 更新。文件变短后重建位置或库重建才导致 409 与流重置；常规保留清理结束已过期的页，不中断实时连接。

## 分页与续传游标

分页和续传游标为 Base64URL 编码的 JSON。入口校验形状、作用域、epoch 和水位，正常重启后仍可使用。格式、作用域或水位不合法时返回 400 invalid_cursor，库身份或位置代次过期时返回 409 cursor_expired。

## 采集状态与错误

| 响应 | reason 或字段 | 客户端行为 |
| --- | --- | --- |
| 200 | capture.index=catching_up | 显示快照水位内已索引的内容，收到进度后刷新。ready 表示这次快照包含扫描完成的提交。 |
| 200 | capture.has_gaps=true 或 trace.incomplete=true | 显示已知不完整，详情 gaps 解释覆盖范围。 |
| 200 | trace.partial_expired=true | 显示剩余保留内容。 |
| 200 | capture.write=stopped | 静态读取最后提交的可用内容。 |
| 400 INVALID_ARGUMENT | invalid_parameter、invalid_cursor | 修正参数或使用该查询返回的游标。 |
| 404 NOT_FOUND | trace_not_found、span_not_found | 该对象没有保留行。 |
| 409 FAILED_PRECONDITION | cursor_expired | 清空相关游标并取新快照。 |
| 412 FAILED_PRECONDITION | trace_disabled | 文件日志关闭，可继续使用日志端点。 |
| 503 UNAVAILABLE | index_catching_up、trace_store_unavailable | 等待索引追赶，或在库恢复后重试。 |
| 500 INTERNAL | trace_read_failed | 原文或数据读取失败，可重试原请求。 |

错误 JSON 形如 {"code":"FAILED_PRECONDITION","safe_message":"cursor expired; reload the snapshot","reason":"cursor_expired"}。失败响应只含错误。管理认证失败仍为现有 401 响应。

## SSE 续传

先请求首屏，再用 resume_cursor 建立流。ready 给出当前已交付水位和 capture。log、trace、span 的 data 分别复用上面的对象格式，携带 seq；SSE id 是对应水位的续传游标。每个实体按稳定 ID 更新，忽略已经应用过的等序号或旧序号。中间版本可归并。

晚到关联的 log 事件沿用 record_id，并带更新后 trace_id、span_id。实时流发送全部更新，列表查询负责判断筛选匹配。

capture 报告采集状态，持久缺口可带 seq 和 gap，只有内存态变化时可以没有 id。保留清理后仍保留的 Trace 用 trace 事件更新 partial_expired。reset 的 data 为 {"reason":"cursor_expired"}，随后断开；重建首屏及已打开的详情后使用新游标连接。

停写或关闭导致连接结束，客户端用最后应用的 id 重连，库停写时新连接返回 503。
