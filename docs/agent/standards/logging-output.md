# 日志与程序输出

本页规定日志的获取方式、级别使用与程序输出的语言，面向编写 Core、SDK 与示例代码的贡献者。
更新时机：日志接口、级别约定或输出语言规则变化时。

## 日志用默认 Logger，依赖显式传递

Core 通过 Go 标准库 `log/slog` 的进程默认 Logger 接收日志。已登记的调用写入所属 Core 的出口，字段、格式和级别见[日志说明](../../reference/management/observability/logs.md)。

### 日志正文

- 每条日志正文写成可独立读懂的句子，DEBUG 也遵循同一规则：明确组件或路由、动作和结果，失败或状态变化时交代原因。结构化字段用于筛选与 Trace 关联，阅读正文就能理解发生了什么。
  - 例如写 `Component rollpig changed from ACTIVE to QUIESCING: idle timeout`，避免只写泛化的状态变化标题再附字段。摘要遵守消息正文、凭据等敏感信息的保护规则。

检查默认折叠的一行能否认出操作对象。账号接入写平台、实例和已知账号，模型请求写来源、提供方和模型，工具与按钮写可信名称。失败说明原因和已确定的后续动作，区分等待连接、自动恢复、部分成功与需要干预的故障。不要将按钮值、令牌、原始工具参数和请求 URL 拼进正文。

### 记录与归属

- Core、SDK 和示例在记录处调用 `slog.Info`、`slog.Warn`、`slog.Error`、`slog.With` 等普通写法，不传日志 ctx，不手工填写 `trace_id`。自定义级别调用 `slog.Log(context.Background(), level, ...)`。Core 与 SDK 的 Handler 继续处理显式上下文。
- 在构造函数、结构字段和包级变量中避免保存 `slog.Default()` 或它的 `With` 结果。
- 在 `tracing.Record`、`tracing.Go`、`Mux.Call` 和队列消费或后台启动的执行入口登记日志归属。SDK 在回调入口登记，日志 Handler 读取登记。[depguard](../../../.golangci.yml) 按文件限制 `internal/shared/logscope` 的引用。
- 不为日志新增构造参数、Options 字段、结构字段或 context 值。组件进程的日志使用 SDK 设置的默认 Logger。

### 显式传递的依赖

- 有状态、按 `data_dir` 区分的 `*state.Store`、`*adapter.Registry`、`*router.Router`、`*policy.Policy` 及各包的 Limits：它们属于具体的 Core 实例，状态与限额需要随该实例装配。
- `*wire.Budget`：`internal/shared/wire` 由 Core 与 SDK 共用，插件侧为 nil，库模式下两边在同一进程，显式参数区分各自的预算归属。
- 需要在测试中推进时间的时钟（构造参数 `now` 或 `Options.Now`）：测试需要控制同一被测实例的时间。
- `supervisor.Spec.Log`：它接收单个插件进程的输出，按该进程绑定来源与会话，保留独立的输出回调。

### 测试与发行脚本

- 测试需要读取 Core 日志时，在构造被测对象之前用 `slog.SetDefault` 指向捕获用的 Handler，并用 `t.Cleanup` 恢复原值；这类测试不调用 `t.Parallel`。
- 测试和发行脚本读取日志来判断程序状态时，用 JSON 日志的结构化字段识别事件。修改日志正文或字段前，核对依赖它们的测试和脚本。

<a id="首次发布前不写兼容层"></a>

## 程序输出用英文

- 日志、错误字符串、CLI 输出、panic 消息、测试失败消息，以及协议中的 safe_message 一律用英文。错误字符串按 Go 惯例小写开头、不加句号，用 `%w` 包装时前面写清正在做什么，例如 `open SQLite: %w`。
- 面向最终用户的文字（WebUI 界面、机器人发给用户的回复）不写在代码里，通过 i18n 词典提供，源语言为英文，另附简体中文。
- 代码注释的语言见[包文档与注释](comments.md#sdk-注释)，仓库文档的语言见[文档技能](../../../.agents/skills/alonabot-docs/SKILL.md#保持说明可用)。
