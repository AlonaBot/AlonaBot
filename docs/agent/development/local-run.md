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

## 普通 Go 构建的组件资源

运行 `go run ./examples/devbot -data-dir <临时目录>` 时，示例用 `component.FromFS` 读取嵌入的工程文件。组件构造函数可省略资源、传入一个 `component.Metadata`，或传入 `component.FromFS(files)` 的结果。CLI 注入的工程资源优先。

- 省略 ID 时，插件使用包路径末段；按包构建的 `main` 使用主模块路径末段；按文件名编译 `main` 时显式填写 ID。Adapter 使用 `alonabot-adapter-<平台>`。缺省名称取 ID，版本取 `0.0.0`。需要保持配置与数据身份时，在 `Metadata.ID` 中写明稳定 ID。
- `FromFS` 以包含 `plugin.yaml` 的目录为根。Adapter 的 `ConfigSchema` 对应 `adapter_config_schema.json`；如果存在 `plugin_config_schema.json`，其组件配置也保留。

  直接填写 `I18n` 和 `Assets` 时使用对应子目录的内容；只嵌入单个 `i18n/` 或 `assets/` 的 `embed.FS` 也可直接传给对应字段。
- Core 在组件数据目录内刷新带所有权标记的资源目录，`component.PackageDir(ctx)/assets` 指向本次启动的文件。Assets 接受普通文件和目录，符号链接会报告具体路径。未声明 Assets 的普通构建返回空路径。
- Service、流式 Service 和工具按 Go 类型推导载荷 Schema。任务参数沿用任务登记检查，按钮与事件总线沿用 JSON 编解码。命令的标量参数在普通构建中显示为 `arg1` 等。使用 `.Optional("tail")` 前先写 `.Args("tail")`。
- `plugintest.New(t).Plugin(p).Start()` 在入口目录含 `plugin.yaml` 时沿用工程扫描，否则使用与直接启动相同的资源来源和校验。
- 独立 `adapter.NewBot` 启动时核对资源清单的角色和平台。声明了账号 Schema 时，补默认值、在已声明的字段及其子值中展开完整的 `${NAME}` 引用，再校验账号配置。未知字段原样传入。未声明 Schema 时沿用原配置。Assets 由 Core 启动组件时释放，独立 Bot 的 `component.PackageDir(ctx)` 返回空串。

### 工具与 HTTP 路由

普通构建可直接通过链式入口登记工具和 HTTP 路由。

```go
p.Tool("lookup").Description("Look up a record").Handle(lookupRecord)
p.HTTP("GET", "/status").Handle(statusHandler)
```

### 对应测试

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

嵌入启动由宿主默认 `slog` 接收 Core 日志，并决定级别和去向。组件日志携带组件 ID。文件日志和调用追踪在嵌入启动中关闭。出站代理见[代理设置](../reference/management/settings.md)。
