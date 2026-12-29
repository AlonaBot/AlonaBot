# 日志与程序输出

本页规定日志怎样记录、正文怎样写，以及程序输出使用什么语言，面向编写 Core、SDK 与示例代码的贡献者。
更新时机：日志接口、正文要求或输出语言规则变化时。

日志的字段、格式和级别见[日志说明](../reference/management/observability/logs.md)。

## 日志正文

每条正文都是能够独立读懂的句子，DEBUG 也一样。只读正文就能知道哪个组件或路由做了什么、结果怎样，失败或状态变化时还要说明原因。结构化字段用于筛选和关联追踪，不能代替正文。

例如写 `Component rollpig changed from ACTIVE to QUIESCING: idle timeout`，不写「状态变化」这样的标题再附上字段。

日志默认折叠成一行，这一行要能认出操作对象：

| 日志 | 写明 |
| --- | --- |
| 账号接入 | 平台、实例和已知账号 |
| 模型请求 | 来源、提供方和模型 |
| 工具与按钮 | 可信的名称 |
| 失败 | 原因和已经确定的后续动作，区分等待连接、自动恢复、部分成功与需要人工处理的故障 |

正文中不写按钮值、令牌、原始工具参数和请求 URL。消息摘要遵守消息正文与凭据的保护规则。

## 日志用默认 Logger，依赖显式传递

Core 通过 `log/slog` 的进程默认 Logger 接收日志，再写入调用所属的 Core。

### 记录与归属

- 在记录日志的地方直接调用 `slog.Info`、`slog.Warn`、`slog.Error` 或 `slog.With`，不传日志 ctx，不手工填写 `trace_id`。Core 与 SDK 的 Handler 仍然处理显式传入的 ctx。
- 自定义级别用 `slog.Log(context.Background(), level, ...)`。
- 不把 `slog.Default()` 或它的 `With` 结果保存在构造函数、结构字段或包级变量中，否则之后替换默认 Logger 不会生效。
- 不为日志增加构造参数、Options 字段、结构字段或 context 值。组件进程使用 SDK 设置的默认 Logger。

日志属于哪次调用，由执行入口登记：`tracing.Record`、`tracing.Go`、`Mux.Call`，以及队列消费和后台任务的启动处。SDK 在回调入口登记。只有这些入口可以引用 `internal/shared/logscope`，由 [depguard](../../.golangci.yml) 按文件限制。

### 显式传递的依赖

以下依赖与日志不同，通过参数传递：

| 依赖 | 原因 |
| --- | --- |
| `*state.Store`、`*adapter.Registry`、`*router.Router`、`*policy.Policy` 与各包的 Limits | 属于某个 Core 实例，按 `data_dir` 区分 |
| `*wire.Budget` | `internal/shared/wire` 由 Core 与 SDK 共用，库模式下两边在同一进程，参数区分各自的预算。插件侧为 nil |
| 测试需要控制的时钟，即构造参数 `now` 或 `Options.Now` | 测试要推进同一个被测实例的时间 |
| `supervisor.Spec.Log` | 接收单个插件进程的输出，按该进程绑定来源与会话 |

### 测试与发行脚本

- 测试需要读取 Core 日志时，在构造被测对象之前用 `slog.SetDefault` 换成捕获用的 Handler，用 `t.Cleanup` 恢复。这类测试不调用 `t.Parallel`。
- 测试和发行脚本根据日志判断程序状态时，读取 JSON 日志的结构化字段。修改日志正文或字段前，先检查依赖它们的测试和脚本。

## 程序输出用英文

- 日志、错误字符串、CLI 输出、panic 消息、测试失败消息和协议中的 `safe_message` 一律用英文。
- 错误字符串以小写开头，不加句号。用 `%w` 包装时，前面写正在做什么，例如 `open SQLite: %w`。
- 给最终用户看的文字，例如 WebUI 界面和机器人的回复，不写在代码里，由 i18n 词典提供。源语言为英文，另附简体中文。

代码注释的语言见[包文档与注释](comments.md#sdk-注释)，仓库文档的语言见[文档技能](../../.agents/skills/alonabot-docs/SKILL.md#保持说明可用)。
