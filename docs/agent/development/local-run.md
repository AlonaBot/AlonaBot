# 开发运行与热部署

本页说明从源码构建 CLI、开发运行插件与热重载，以及用 `plugintest` 在 `go test` 中启动真实 Core 测试插件的写法，面向在本机运行开发组件、编写插件测试或维护测试套件的贡献者。
更新时机：开发运行命令、热重载行为或协议检查变化时；`plugintest` 的入口、投递方法或发送记录接口变化时。

先构建 CLI：`go build -o bin/alonabot ./cmd/alonabot`。在仓库根目录用以下三步得到第一条回复（使用 fish）：

1. 创建工程：`bin/alonabot init ./alonabot-plugin-hello`。
2. 运行：`bin/alonabot run ./alonabot-plugin-hello`。
3. 在同一个终端输入 `/hello`，看到 `Hello AlonaBot`；Ctrl-C 停止 Core。

有开发目录时缺省自动重载；修改源码、翻译或配置后再输入 `/hello` 即可观察新回复。`--reload=false` 关闭重载。

回环注入、配置、热重载与同进程调试见 [devbot 教程](../../../examples/devbot/README.zh-CN.md)。

## 独立开发组件

独立开发组件的构建产物沿用包清单协议检查。`run` 和 `test` 在创建状态库前拒绝不兼容的 SDK。`run --reload` 会报告拒绝原因并清理本次构建，原开发进程继续服务。

组件作者的完整用法在文档站：命令与参数见 [CLI 参考](https://alonabot.github.io/docs/reference/cli)，插件测试见[插件测试](https://alonabot.github.io/docs/tutorial/testing)与[测试进阶](https://alonabot.github.io/docs/advanced/testing)，同进程运行见[架构页「同进程模式」](https://alonabot.github.io/docs/internals/architecture#同进程模式与独立-bot)。普通 Go 构建的组件资源见[组件资源](https://alonabot.github.io/docs/tutorial/embedded#普通-go-构建的组件资源)。

在 Go 程序中运行 Core 见[嵌入 Core](embedded-core.md)。

## 插件测试

测试插件时，从 `plugintest.New(t)` 开始登记插件和配置，再调用 `Start()` 启动测试套件。

```go
h := plugintest.New(t).Plugin(p).Config(p, cfg).Admin("owner").Start()
```

在 `plugintest` 中用 `h.Event(chat, user, definition, payload)` 投递 Adapter 扩展事件。直接保留 `event.Event[T](name, version)` 返回的 `event.Definition[T]`，并传入类型为 `T` 的载荷值。

标准消息用 `h.Message(chat, user, content)`，按钮用 `h.Click(user, sent, actionID)`，连接现有 Core 时用 `connection.Event(ctx, incoming)` 注入完整标准事件。

`Harness.TakeBackgroundSends()` 与 `Harness.WaitBackgroundSends(...)` 取走后台发送记录，之后的调用只返回尚未取走的记录。

插件测试的 `Result.RequireReply` 检查 Handler 错误与单次发送的文本。

测试套件自身的测试入口见[已有测试入口](verification.md#已有测试入口)。
