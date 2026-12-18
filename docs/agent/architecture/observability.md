# 可观测性

本页说明 Core 的调用追踪、诊断包、资源遥测与调试事件注入分别由哪些模块采集、保存与提供，面向维护追踪与日志代码、诊断导出、遥测采样或调试接口的贡献者。
更新时机：追踪采集范围、日志归属、追踪库恢复或保留预算变化时；诊断数据来源、共用入口或脱敏所有者变化时；遥测采样对象、历史缓冲或读取端点变化时；调试事件的注入路径、观察器或锁外等待规则变化时。

## 调用追踪

查询端点见[追踪查询与实时更新](../../reference/management/observability/traces.md)。

### 嵌入启动

嵌入启动（`embedded.New().Start(ctx)`）由宿主默认 `slog` 决定 Core 日志的级别和去向。Core 自身的日志不自动附加 `trace_id`，也不进入近期日志缓冲。组件的转发日志保留组件 ID 和调用关联，仍遵循本次 Core 的来源级别。嵌入启动关闭日志文件及调用追踪。

### 追踪库

日志文件启用时，Core 在 `logs/trace.sqlite` 记录命令、事件、定时、延续、等待、Service、Hook、工具和发送的调用边界。调高日志阈值只影响日志正文出口，Span 仍然采集。步骤保存可信身份、状态、公开错误码及回执计数。Span 不含正文。官方 Agent 的[执行记录](../../reference/management/observability/logs.md#agent-执行记录)单独分组采集。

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

关闭 `log.file.enabled` 时停止文件与追踪详情写入；模型用量继续写入状态库。追踪库复用 `log.file.max_age_days`，使用独立一份 `log.file.max_total` 保留预算。执行记录按 `log` 下的三项保留天数清理，共用该预算。recent、history 和 stream 的请求方式及响应结构独立于追踪库。

## 诊断包采集

命令与端点见[诊断包](../../reference/management/observability/diagnostics.md)。

`internal/core/diagnostics` 负责诊断数据收集、脱敏与 zip 写入。`internal/core/manage` 的诊断端点与 `cmd/alonabot` 的 `diagnose` 共用 `Write(ctx context.Context, w io.Writer, src Source, opts Options) error`。`Running` 复用当前 `state/component.Store` 与 Schema 回调；`Directory` 对已有 `core.lock` 的只读句柄用 `x/sys` 取得与 Core 相同的 flock / LockFileEx 独占锁，用现有 GORM/SQLite 只读查询主库及已有 WAL 的临时副本。诊断包复用 `state/component` 的记录类型、`contracts/configschema` 的迁移与秘密路径及 `internal/core/secret` 的引用格式；认证、HTTP 响应与 CLI 输出替换由各入口负责。

## 资源遥测采集

`internal/core/telemetry` 负责后台周期采集 Core 主进程及各独立组件进程树（经 `internal/core/process.SampleTrees` 纯 Go 跨平台采集）的整机归一化 CPU%、常驻内存（RSS）与运行时间，并在内存中维护固定容量环形历史缓冲（零 SQLite 写入开销）。`internal/app` 装配采样器并注入 `manage.Options.Telemetry`，管理 API 经 `GET /api/v2/core/telemetry` 提供只读快照，同时 `GET /api/v2/core` 返回 Core 启动时刻 `started_at`。

## 调试事件注入

端点与 CLI 见[调试接口](../../reference/management/observability/debug.md)。

调试事件经管理认证后的 `POST /api/v2/debug/events` 注入运行实例，复用入站身份、平台权限、媒体登记与正常路由，保留真实 Adapter 的接收游标。Router 的短期观察器按来源事件与 trace 汇总实际 Handler 的 Outcomes、调用前参数解析/准入的 Diagnostics 及实际发送回执；调试观察和平台调用在管理元数据写锁及 GC 临界区外等待，各自沿用实例代次、菜单 worker 与 Core 生命周期。真正元数据写入继续串行并按原顺序回收。请求结束或取消即释放观察器，Core 和组件继续运行。`sdk/debug` 对外转换标准 SDK 消息与结果；`plugintest.Connect` 只持有客户端 context。
