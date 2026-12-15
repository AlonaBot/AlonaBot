# 开发运行与热部署

先构建 CLI：`go build -o bin/alonabot ./cmd/alonabot`。在仓库根目录用以下三步得到第一条回复（使用 fish）：

1. 创建工程：`bin/alonabot init ./alonabot-plugin-hello`。
2. 运行：`bin/alonabot run ./alonabot-plugin-hello`。
3. 在同一个终端输入 `/hello`，看到 `Hello AlonaBot`；Ctrl-C 停止 Core。

有开发目录时缺省自动重载；修改源码后再输入 `/hello` 即可观察新回复。`--reload=false` 关闭重载。

回环注入、配置、热重载与同进程调试见 [devbot 教程](../../../examples/devbot/README.zh-CN.md)。

## 独立开发组件

独立开发组件的构建产物沿用包清单协议检查。`run` 和 `test` 在创建状态库前拒绝不兼容的 SDK。`run --reload` 会报告拒绝原因并清理本次构建，原开发进程继续服务。

组件作者的完整用法在文档站：命令与参数见 [CLI 参考](https://alonabot.github.io/docs/reference/cli)，插件测试见[插件测试](https://alonabot.github.io/docs/tutorial/testing)与[测试进阶](https://alonabot.github.io/docs/advanced/testing)，同进程运行见[架构页「同进程模式」](https://alonabot.github.io/docs/internals/architecture#同进程模式)。

## 插件测试

测试插件时，从 `plugintest.New(t)` 开始登记插件和配置，再调用 `Start()` 启动测试套件。

```go
h := plugintest.New(t).Plugin(p).Config(p, cfg).Admin("owner").Start()
```

在 `plugintest` 中用 `h.Event(chat, user, definition, payload)` 投递 Adapter 扩展事件。直接保留 `event.Event[T](name, version)` 返回的 `event.Definition[T]`，并传入类型为 `T` 的载荷值。

标准消息用 `h.Message(chat, user, content)`，按钮用 `h.Click(user, sent, actionID)`，连接现有 Core 时用 `connection.Event(ctx, incoming)` 注入完整标准事件。

`Harness.TakeBackgroundSends()` 与 `Harness.WaitBackgroundSends(...)` 取走后台发送记录，之后的调用只返回尚未取走的记录。

普通 Go 构建的组件资源见[组件资源](../../reference/sdk/component-resources.md)。

## 对应测试

修改相关实现时，对应的已有测试与验证方式：

- 库模式公开入口：`embedded/embedded_test.go` 的 `TestLibraryLifecycle`。
- Core 装配、组件安装与管理入口用本地测试验证。
- 开发 CLI 与热部署：`tests/e2e/`。
- Adapter 调试目录与调用：`go test -race ./internal/core/adapter/remote -run '^TestDebugAdapter$'`。
- 插件测试套件：`go test -race -count=2 ./plugintest/... ./examples/plugins/...`；连接运行中 Core 的链路见 `plugintest/debug_test.go`，LLM 替身见 `plugintest/llm_test.go`。

## 在 Go 程序中运行 Core

主程序用 `embedded.New().Plugin(hello.New()).Console().Run()` 装配终端对话。省略 `Console()` 时继续提供管理端口，终端输入由应用自己掌管。现有的 `DataDir`、`Listen`、日志与调优设置都可链式调用。

### 挂载 HTTP 服务

已有 HTTP 服务用 `Start(ctx)` 启动 Core，然后挂载公开路由：

```go
core, err := embedded.New().
    BaseURL("https://example.com/bot").
    Plugin(hello.New()).
    Start(ctx)
if err != nil {
    return err
}
mux.Handle("/bot/", http.StripPrefix("/bot", core.Handler()))
```

`BaseURL` 的路径与挂载前缀一致。宿主入口公开已登记的插件路由、平台回调和媒体链接，私有页面返回 401。用 `Listen` 单独开启管理 API、WebUI 和需登录的页面。取消启动 context 后调用 `core.Wait()`。Core 拒绝新请求，关闭升级连接并等待普通请求排空，满 `STOP_TOTAL`（默认 10 秒）后断开仍未完成的请求。

未设置 `DataDir` 时使用临时目录，清理后才返回。

### 实例与插件

用 `Instance` 和 `PluginConfig` 配置同一建造者登记的组件。代码会完整替换同名账号及指定组件的配置对象。管理端可查看脱敏后的有效配置。要修改这些配置，更新宿主代码后重新启动。用 `Admin` 追加运行期管理员。已安装组件继续从数据目录或管理端配置。

### 启动日志

嵌入启动由宿主默认 `slog` 接收 Core 日志，并决定级别和去向。组件日志携带组件 ID。文件日志和调用追踪在嵌入启动中关闭。出站代理见[出站代理](../../reference/management/network-proxy.md)。
