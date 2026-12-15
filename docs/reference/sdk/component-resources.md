# 普通 Go 构建的组件资源

本页说明普通 `go build` 构建的组件如何提供清单、Schema、文案与 Assets，以及运行时读取组件目录的规则，面向不经 CLI 构建组件的作者。
更新时机：`component.Metadata`、`component.FromFS`、组件目录入口或资源校验变化时。

## 提供资源

运行 `go run ./examples/devbot -data-dir <临时目录>` 时，示例用 `component.FromFS` 读取嵌入的工程文件。组件构造函数可省略资源、传入一个 `component.Metadata`，或传入 `component.FromFS(files)` 的结果。CLI 注入的工程资源优先。

### 组件身份

省略 ID 时，插件使用包路径末段；按包构建的 `main` 使用主模块路径末段；按文件名编译 `main` 时显式填写 ID。Adapter 使用 `alonabot-adapter-<平台>`。缺省名称取 ID，版本取 `0.0.0`。需要保持配置与数据身份时，在 `Metadata.ID` 中写明稳定 ID。

### 从文件系统读取

`FromFS` 以包含 `plugin.yaml` 的目录为根。Adapter 的 `ConfigSchema` 对应 `adapter_config_schema.json`；如果存在 `plugin_config_schema.json`，其组件配置也保留。

直接填写 `I18n` 和 `Assets` 时使用对应子目录的内容；只嵌入单个 `i18n/` 或 `assets/` 的 `embed.FS` 也可直接传给对应字段。

### Assets 目录

Core 在组件数据目录内刷新带所有权标记的资源目录，`component.PackageDir(ctx)/assets` 指向本次启动的文件。Assets 接受普通文件和目录，符号链接会报告具体路径。未声明 Assets 的普通构建返回空路径。

### 载荷推导与命令参数

Service、流式 Service 和工具按 Go 类型推导载荷 Schema。任务参数沿用任务登记检查，按钮与事件总线沿用 JSON 编解码。命令的标量参数在普通构建中显示为 `arg1` 等。使用 `.Optional("tail")` 前先写 `.Args("tail")`。

### 测试套件

`plugintest.New(t).Plugin(p).Start()` 在入口目录含 `plugin.yaml` 时沿用工程扫描，否则使用与直接启动相同的资源来源和校验。

### 独立 Bot

独立 `adapter.NewBot` 启动时核对资源清单的角色和平台。声明了账号 Schema 时，补默认值、在已声明的字段及其子值中展开完整的 `${NAME}` 引用，再校验账号配置。未知字段原样传入。未声明 Schema 时沿用原配置。Assets 由 Core 启动组件时释放，独立 Bot 的 `component.PackageDir(ctx)` 返回空串。

## 运行时读取组件目录

`sdk/component` 提供 `DataDir(ctx)` 与 `PackageDir(ctx)`。目录入口要求所属组件已就绪，提前调用会 panic。普通构建使用 `Metadata.Assets` 时，`PackageDir` 返回包含 `assets/` 的 Core 受管目录；省略 Assets 时返回空串。
