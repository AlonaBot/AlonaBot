# 日志摘要与详情

每条日志正文（包括 DEBUG）用自然语言说明发生了什么，直接包含组件或路由、状态变化与失败原因。结构化字段用于筛选和关联。正文已包含的错误在控制台只显示一次。

## 控制台与日志文件

Core 控制台在 INFO、DEBUG 隐去源码位置，WARN 及以上保留。如需查看完整的结构化字段、Trace、源码位置和错误，可读取日志文件或查询管理 API。

新写入的日志以 JSON 行保存完整记录（`time`、`level`、`source`、`message`、`attrs`、`trace_id`），另存稳定的 `record_id` 和可直接取得的 `span_id`，控制台格式与文件格式独立。历史查询同时读取既有文本记录和新 JSON 记录，保留来源、级别及 Trace 筛选。

`--log-format=json` 继续提供完整结构化 stderr。

INFO 记录接入、处理、发送及休眠唤醒摘要，内部事务与中间状态为 DEBUG；正文、模型输入输出、工具参数和凭据沿用现有保护规则。

### 回复修饰关联

运行期 `runtime/reply.sqlite` 只保存本次 Session 的回复修饰关联，启动时清理旧运行数据，Session 结束时删除对应行。

## 消息摘要

消息摘要由 Core 统一生成，来源标签为 `Adpt:<adapter_id>/<instance_id>`。入站私聊显示 `private Alice(111) → hello`，群聊显示 `group 测试群(7890) · Alice(111) → hello`；话题附带 `thread <ID>`。

群名优先使用事件显示名，缺省时读取会话目录；缺少名称只显示 ID。出站成功以 `←` 显示会话与内容，失败以 WARN 保留原因；编辑、撤回、成员进出、回应和按钮点击也生成一行摘要。标准按钮点击载荷没有标签，摘要显示 `clicked button`。

### 正文开关与展示限制

`core_config.json` 的 `log.message_content` 默认为 `true`。`GET /api/v2/logs/message-content` 返回 `{"message_content":true}`；`PUT` 提交 `{"message_content":false}`，保存后立即生效，无需重启。缺少字段、null 或非布尔值返回 400。

关闭后文字和 Markdown 仅显示 `[text 23 chars]`（原文 rune 数），媒体占位保持不变。开启时全部文字共用 80 个 rune 的展示预算，超出显示 `…`；换行显示为 `⏎`，其他控制字符去除。

URL 和 data URL 显示为 `[url]`；媒体只显示 `[image]`、`[voice 3s]`、`[video]`、`[file name.pdf]`、`[buttons×2]`、`[reply]`、`[@name]`、`[forward×2]` 或 `[extension]`，省略媒体来源、base64、引用快照及扩展载荷。

## 启动日志

组件各启动路径统一记录一条 INFO：`Component alonabot-agent-official started (v0.4.0, PID 84820)`。代次、启动方式留在结构化字段，状态转换为 DEBUG。首次生成管理令牌时输出数据目录和令牌文件完整路径；后续启动显示管理地址与监听地址。

## 调用追踪

### 嵌入启动

嵌入启动（`embedded.New().Start(ctx)`）由宿主默认 `slog` 决定 Core 日志的级别和去向。Core 自身的日志不自动附加 `trace_id`，也不进入近期日志缓冲。组件的转发日志保留组件 ID 和调用关联，仍遵循本次 Core 的来源级别。嵌入启动关闭日志文件及调用追踪。

### 追踪库

日志文件启用时，Core 在 `logs/trace.sqlite` 记录命令、事件、定时、延续、等待、Service、Hook、工具和发送的调用边界。调高日志阈值只影响日志正文出口，Span 仍然采集。步骤保存可信身份、状态、公开错误码及回执计数。消息正文、参数值、返回内容和凭据只沿原有业务与日志路径处理。

### SDK 回调的日志归属

使用新版 SDK 重新构建组件后，SDK 回调所在 goroutine 内调用默认 `slog` 或 `log.Print` 时，日志自动归到当前调用。带属性和分组的默认 Logger 保留同样的归属。嵌套回调使用内层的身份，退出后恢复外层。

带调用身份的显式上下文优先于自动归属。直接传入 `context.Background()` 与调用普通 `slog.Info` 使用相同的规则。`c.Logger()` 始终使用其已绑定的调用，跨 goroutine 工作也可使用。回调取消后，默认日志只保留组件来源。总线事件和生命周期回调没有调用编号，日志只归组件。

`embedded.New().Run()` 也按回调确定自身组件及日志级别。自行启动的 goroutine、定时器和共用工作协程沿用进程默认出口，在独立进程归组件，在 `Run()` 归 Core。读取协程编号失败时也沿用该出口。使用 `Start(ctx)` 时，宿主继续处理默认日志。

绑定 Logger 将调用标记随派生上下文交给宿主 Handler，保留调用者的上下文值、期限和取消信号。经过另一个 Core 的 Logger 时，转发保留已绑定的调用身份。

### Core 步骤与日志归属

Core 在 Mux、组件调用及各执行起点采集步骤。一次 Hook 步骤覆盖请求准备和回包校验，即使准备失败、尚未发出组件调用也会保存。

Core 接管默认日志时，调用协程内的普通 `slog` 日志自动关联当前步骤。Core 日志的 `trace_id` 只出现在记录根级，关闭文件日志时仍提供调用编号。多个接管默认日志的 Core 同进程运行时，已登记的调用按所属 Core 的出口和来源级别写入。Core 在调用取消或超时后写出的日志仍关联原步骤；组件回调此时只保留组件来源。后台循环、普通管理请求和入站摘要仍独立显示。

### 索引恢复与采集缺口

日志正文留在原文件。Core 使用可信 Span，或认证 Session 与出站调用编号建立日志关联。日志的普通属性继续留在原文件，仍在追加的半行等待完整后再索引。关闭前排空已接纳变更，重启沿文件检查点补齐索引。写入落后、失败或无法恢复的范围写入采集缺口。

已提交开始记录的步骤若丢失终态，writer 在仍有待回补终态时每秒检查写入是否恢复，空闲时也补写已观测结果；重启时仍未观察到结束的步骤标为中断。

库损坏时当前运行停止追踪写入，启动时隔离至 `trace.sqlite.corrupt` 并重建保留日志的索引。文件中由 Core 写入的根标识可恢复为历史分组，并标记原来的 Span 已缺失。

### 保留预算

关闭 `log.file.enabled` 时停止持久化。追踪库复用 `log.file.max_age_days`，使用独立一份 `log.file.max_total` 保留预算。原始日志与追踪数据的保留上限合计两份 `max_total`。现有 recent、history 和 stream 的请求方式及响应结构保持原样。

## 追踪查询与实时更新

调用以下接口须通过相同的管理认证。时间为带时区的 RFC3339，可含纳秒。响应中的 seq、snapshot_seq 是十进制字符串。结束时间未知时为 null。旧 recent、history 和未选择 format=trace 的 stream 继续使用原请求和响应格式。

### `GET /api/v2/logs/query`

- 参数：view、from、to、date、source、instance_id、level、q、trace_id、span_id、root_category、contains_category、limit、cursor。
- 200 响应：view、rows、首屏 counts、快照与前后游标。rows 的元素各有一个 log 或 trace。

### `GET /api/v2/traces/{id}`

- 参数：id 为完整 Trace ID。
- 200 响应：trace、root_span、event_id、event_type、observed_at、reason、coverage、gaps、content_state 与快照。根已缺失或历史只有日志时 root_span 为 null。

### `GET /api/v2/traces/{id}/spans`

- 参数：默认第一层。parent_span_id 列出直接孩子，接受 limit、cursor。也可只传 span_id 定位步骤。
- 200 响应：分页模式返回 spans 与前后游标；定位模式返回 path 与 missing_parent_span_id。两种模式均返回快照与 content_state。

### `GET /api/v2/traces/{id}/logs`

- 参数：缺省整个 Trace。span_id 选定一个步骤，scope=direct 取直接日志、scope=subtree 取该步与保留父子边可达的后代。scope 依赖 span_id，缺省 direct。接受 limit、cursor。
- 200 响应：logs、快照及前后游标。

### `GET /api/v2/logs/stream?format=trace`

- 参数：cursor 或 Last-Event-ID。两者皆有时以后者为准，省略时从当前水位开始。
- 200 响应：text/event-stream。事件见下。

### Trace 与 Span 标识

Trace/Span 标识是完整的 32 位十六进制，接受大小写。Trace 详情和其子端点读取完整保留范围，主列表筛选不传给详情。树的第一层显示根的孩子和断父分支；步骤定位返回从最老的可见祖先到所选步骤的 path，缺失父 ID 为 null 或实际缺失的 ID。content_state 固定 disabled。

### 主列表筛选

- view 默认 trace，另可选 raw。trace 视图混排 Trace 摘要和未分组日志。
- from、to 分别默认无界，含 from、不含 to；date=YYYY-MM-DD 指 Core 本地日，与 from/to 互斥。原始日志按记录时间，Trace 按入口时间筛选。
- source 与 instance_id 均可重复，各自及二者之间取 OR。source 精确匹配组件日志来源，instance_id 匹配平台账号标签。未指定时读取全部来源。
- level 可重复，支持 debug、info、warn、error、critical，默认全部。ERROR 与 CRITICAL 分开。自定义 slog 级别按相邻标准级别的下界归类；原始日志保留实际级别名。
- q 对字面子串做不区分大小写匹配，日志查正文、结构化属性、原始记录和索引中的 Trace ID，Trace 另查固定标题、ID、步骤类别或操作名。trace_id、span_id 按可信索引精确定位。root_category 筛入口，contains_category 要求有对应类别的保留步骤。
- 不同维度取 AND。Trace 按日志命中时，同一条关联日志须满足指定的来源、级别、关键词、时间窗及步骤条件。未指定级别时也可用固定 Trace 入口来源匹配 source、固定文字匹配 q。账号来源由关联日志证明。
- limit 缺省 50，上限为生效的 OPTIONS_PAGE 的十倍。下一页使用 prev_cursor 或 next_cursor，重复相同筛选和有效 limit。首屏 counts 分别报告 logs、traces、logs_by_level；后续页省略 counts。

### 首屏响应

下面示例展示原始日志的首屏。追踪视图也有相同的 counts 和游标字段；其已分组行以 trace 替代 log。快照由 snapshot_seq、resume_cursor 和 capture 组成。

Core 日志优先展示索引中的 `trace_id`。索引尚无编号时，日志行可展示文件中完整的 32 位十六进制编号，仍作为独立日志列出。旧文本日志的短编号保留在属性里。Trace 分组和步骤关联使用可信索引。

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

### Trace 摘要

Trace 摘要带 trace_id、root_span_id、root_category、title、source、started_at、ended_at、status、categories、span_count、log_count、logs_by_level、partial_expired、incomplete、seq。摘要计数始终取完整保留范围。

历史仅日志的分组保持 root_span_id、root_category、status、ended_at 为 null。

### Span 字段

Span 带 span_id、trace_id、parent_span_id、category、operation、name、source、target、started_at、observed_at、ended_at、status、reason、error_code、partial、attributes、child_count、seq。子节点数为当前保留值；错误码为公开枚举名，缺失值为 null。

### 采集范围与缺口

详情的 capture.has_gaps 与摘要中的 gaps 使用相同范围，只包含当前 Trace 的缺口及与其观测时间重叠的全局缺口。详情的 coverage.spans 为 observed 或 logs_only，分别表示 Core 采集的调用和仅由历史日志还原的分组。

### 步骤属性与缺口字段

Span 的 attributes 按实际采集返回 phase、matched_event_id、ack_count、receipt 及 accepted、rejected、unknown、not_attempted 四类回执计数。gaps 列出 reason、from、to、count、scope，可能带 trace_id；未知计数为 null。

### 排序与分页快照

原始日志沿本地日、卷号与偏移倒序，追踪视图按入口或记录时间倒序，步骤按开始时间正序。首屏水位冻结后续页的新成员和顺序，最新状态仍可读取。首屏计数和正文使用同一批已打开的日志卷，卷在快照前已轮转时会跳过。

晚到关联可使普通行并入 Trace，并在后续事件中以原 record_id 更新。文件变短后重建位置或库重建才导致 409 与流重置；常规保留清理结束已过期的页，不中断实时连接。

### 分页与续传游标

分页和续传游标为 Base64URL 编码的 JSON。入口校验形状、作用域、epoch 和水位，正常重启后仍可使用。格式、作用域或水位不合法时返回 400 invalid_cursor，库身份或位置代次过期时返回 409 cursor_expired。

### 采集状态与错误

| 响应 | reason 或字段 | 客户端行为 |
| --- | --- | --- |
| 200 | capture.index=catching_up | 显示快照水位内已索引的内容，收到进度后刷新。ready 表示这次快照包含扫描完成的提交。 |
| 200 | capture.has_gaps=true 或 trace.incomplete=true | 显示已知不完整，详情 gaps 解释覆盖范围。 |
| 200 | trace.partial_expired=true | 显示剩余保留内容。 |
| 200 | capture.write=stopped | 静态读取最后提交的可用内容。 |
| 400 INVALID_ARGUMENT | invalid_parameter、invalid_cursor | 修正参数或使用该查询返回的游标。 |
| 404 NOT_FOUND | trace_not_found、span_not_found | 该对象没有保留行。 |
| 409 FAILED_PRECONDITION | cursor_expired | 清空相关游标并取新快照。 |
| 412 FAILED_PRECONDITION | trace_disabled | 文件日志关闭，可继续使用旧日志接口。 |
| 503 UNAVAILABLE | index_catching_up、trace_store_unavailable | 等待索引追赶，或在库恢复后重试。 |
| 500 INTERNAL | trace_read_failed | 原文或数据读取失败，可重试原请求。 |

错误 JSON 形如 {"code":"FAILED_PRECONDITION","safe_message":"cursor expired; reload the snapshot","reason":"cursor_expired"}。失败响应只含错误。管理认证失败仍为现有 401 响应。

### SSE 续传

先请求首屏，再用 resume_cursor 建立流。ready 给出当前已交付水位和 capture。log、trace、span 的 data 分别复用上面的对象格式，携带 seq；SSE id 是对应水位的续传游标。每个实体按稳定 ID 更新，忽略已经应用过的等序号或旧序号。中间版本可归并。

晚到关联的 log 事件沿用 record_id，并带更新后 trace_id、span_id。实时流发送全部更新，列表查询负责判断筛选匹配。

capture 报告采集状态，持久缺口可带 seq 和 gap，只有内存态变化时可以没有 id。保留清理后仍保留的 Trace 用 trace 事件更新 partial_expired。reset 的 data 为 {"reason":"cursor_expired"}，随后断开；重建首屏及已打开的详情后使用新游标连接。

停写或关闭导致连接结束，客户端用最后应用的 id 重连，库停写时新连接返回 503。
