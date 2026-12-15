# 日志摘要与详情

本页说明日志正文、控制台与文件格式、消息摘要、日志级别与日志端点，以及调用追踪的采集与日志归属，面向排查运行问题的运维者与维护日志代码的贡献者。
更新时机：日志格式、摘要规则、日志端点或追踪采集变化时。

每条日志正文（包括 DEBUG）用自然语言说明发生了什么，直接包含组件或路由、状态变化与失败原因。结构化字段用于筛选和关联。正文已包含的错误在控制台只显示一次。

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

调用追踪的查询端点见[追踪查询与实时更新](traces.md)。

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

库损坏时当前运行停止追踪写入，启动时隔离至 `trace.sqlite.corrupt` 并重建保留日志的索引。文件中由 Core 写入的根标识可恢复为历史分组，并标记原 Span 已缺失。

### 保留预算

关闭 `log.file.enabled` 时停止持久化。追踪库复用 `log.file.max_age_days`，使用独立一份 `log.file.max_total` 保留预算。原始日志与追踪数据的保留上限合计两份 `max_total`。recent、history 和 stream 的请求方式及响应结构独立于追踪库。
