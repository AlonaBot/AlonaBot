# 开发运行与热部署

先构建 CLI：`go build -o bin/alonabot ./cmd/alonabot`。在仓库根目录用以下三步得到第一条回复（使用 fish）：

1. 创建工程：`bin/alonabot init ./alonabot-plugin-hello`。
2. 运行：`bin/alonabot run ./alonabot-plugin-hello`。
3. 在同一个终端输入 `/hello`，看到 `Hello AlonaBot`；Ctrl-C 停止 Core。

有开发目录时缺省自动重载；修改源码后再输入 `/hello` 即可观察新回复。`--reload=false` 关闭重载。

回环注入、配置、热重载与同进程调试见 [devbot 教程](../../../examples/devbot/README.zh-CN.md)。

独立开发组件的构建产物沿用包清单协议检查。`run` 和 `test` 在创建状态库前拒绝不兼容的 SDK。`run --reload` 会报告拒绝原因并清理本次构建，原开发进程继续服务。

组件作者的完整用法在文档站：命令与参数见 [CLI 参考](https://alonabot.github.io/docs/reference/cli)，插件测试见[插件测试](https://alonabot.github.io/docs/tutorial/testing)与[测试进阶](https://alonabot.github.io/docs/advanced/testing)，同进程运行见[架构页「同进程模式」](https://alonabot.github.io/docs/internals/architecture#同进程模式)。

测试插件时，从 `plugintest.New(t)` 开始登记插件和配置，再调用 `Start()` 启动测试套件。

```go
h := plugintest.New(t).Plugin(p).Config(p, cfg).Admin("owner").Start()
```

在 `plugintest` 中用 `h.Event(chat, user, definition, payload)` 投递 Adapter 扩展事件。原先用 `event.Type` 保存的声明直接保留 `event.Event[T](name, version)` 返回的 `event.Definition[T]`，并传入类型为 `T` 的载荷值。标准消息用 `h.Message(chat, user, content)`，按钮用 `h.Click(user, sent, actionID)`，连接现有 Core 时用 `connection.Event(ctx, incoming)` 注入完整标准事件。

修改相关实现时，对应的集成测试位于：

- 库模式公开入口：`embedded/embedded_test.go` 的 `TestLibraryLifecycle`；Core 装配、组件安装与管理入口：`internal/app/integration/`；开发 CLI 与热部署：`tests/e2e/`。
- Adapter 调试目录与调用：`go test -race ./internal/core/adapter/remote -run '^TestDebugAdapter$'`。
- 插件测试套件：`go test -race -count=2 ./plugintest/... ./examples/plugins/...`；连接运行中 Core 的链路见 `plugintest/debug_test.go`，LLM 替身见 `plugintest/llm_test.go`。
