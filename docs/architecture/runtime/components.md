# 组件页面与资源

本页说明组件页面、图标、配置示例图片、更新日志和资源目录怎样打包、检查与读取，面向修改组件构建、安装或资源读取的贡献者。
更新时机：资源的打包内容、检查阶段、负责模块或读取条件变化时，组件页面在 WebUI 中的加载方式变化时。

端点与清单写法见[包信息与组件页面](../../reference/management/components/package-info.md)。

## 资源从构建到读取

| 资源 | 构建时检查 | 安装时检查 | 读取 |
| --- | --- | --- | --- |
| 组件页面 | `build/pluginkit` | `packages` | `component.Assets.OpenPage` |
| 图标 | `build/pluginkit` | `packages` | `component.Assets.OpenIcon` |
| 配置示例图片 | `build/pluginkit` | `packages` | `component.Assets.OpenExample` |
| WebUI 文件 | `build/pluginkit` | `packages` | `component.Assets.OpenWebUI` |
| 更新日志 | `build/pluginkit` | `packages` | `changelog.Service` |

安装时重新检查，是因为安装包可能来自其他构建工具。

[`component.Assets`](../../../internal/core/component/assets.go) 在组件锁内核对安装状态并打开文件，拒绝符号链接，也不提供声明范围之外的文件。`internal/api` 只处理认证与响应头。文件打开后即可释放锁，组件随后更新也不影响正在发送的内容。

读取资源不会唤醒休眠的组件。

## 组件页面

### 声明与提供

- `contracts/manifest` 解析 `plugin.yaml` 中的页面声明。
- `component` 从已启用组件的清单生成页面列表，并翻译标题。
- 页面地址包含发布版本。读取时版本必须与当前安装一致，因此更新后旧地址返回 404，不会混用新旧文件。

开发模式使用同一套读取流程，只有文件来源不同：

| 启动方式 | 文件来源 |
| --- | --- |
| `alonabot` 开发命令 | 监控工程中的页面目录，构建成功后发布新版本 |
| 嵌入模式 | `component.FromFS` 传入的文件系统 |

页面的业务数据由组件的 HTTP 路由提供，经 `httpproxy` 转发。它会移除响应中的跨域授权头，包括 trailer 中的，避免组件自行放宽跨域访问。

[`examples/plugins/showcase`](../../../examples/plugins/showcase) 演示静态页面和独立的数据接口。

### 在 WebUI 中加载

页面的公共样式和脚本由 WebUI 提供，Core 只提供文件：

1. WebUI 读取页面 HTML，在业务脚本之前加入公共样式和脚本。
2. WebUI 把结果放进沙箱 iframe。
3. 页面中的相对地址仍按原页面地址加载。脚本需要地址时读取 `document.baseURI`。

`window.AlonaBot`、公共 CSS 类名、`--ab-*` 变量和 `alonabot.plugin` 消息是页面依赖的接口，由 WebUI 保持兼容。组件维护自己的 HTML、脚本、样式和数据接口。

### Agent 页面

官方 Agent 的人格、MCP、技能、记忆和用户任务页面也使用这套方式，业务接口见[管理 API](../../reference/management/api.md#管理-api)。

- 每轮对话读取当前人格，并在开始时固定技能列表。
- MCP 的连接状态、重连和停止由一处统一处理。连接断开后保留最近一次取得的工具目录。
- 用户任务通过 SDK 查询和取消，由 Core 保存。

数据的保存位置见[状态归属](../state-ownership.md)。

## 配置示例图片

配置 Schema 可以为字段附上示例图片：

1. `contracts/configschema` 检查示例的写法，由 `Schema.ExampleImages` 列出引用的图片。`contracts/i18n` 检查示例的翻译。
2. 构建时确认两种配置 Schema 引用的图片都存在，并收入安装包。安装和更新时再次检查。
3. 读取时使用正在运行的代次所属的安装包，只提供其中 `plugin_config_schema.json` 引用的图片。

更新过程中的新版本和未应用的配置不影响读取结果。

## 更新日志

组件的更新日志在 `check`、`build` 和 `pack` 时检查，打包时保留原文。

Core 的更新日志来自 `changelog/v<SemVer>/` 下的中英文文件，经 `changelog_core.go` 编入程序。读取时不访问磁盘。

## 普通 Go 构建的资源目录

不经 `alonabot build` 构建的组件通过 `component.Metadata.Assets` 传入资源文件。启动这类组件时，Core 把文件复制到组件数据目录下的受管目录：

- 先完整复制，再替换旧目录。复制失败时保留上一次的资源。
- 目录中有 Core 的标记文件。同名目录没有标记时拒绝启动，避免删除组件自己的数据。
- 只接受普通文件和目录，不接受符号链接。

组件通过 `component.PackageDir(ctx)` 下的 `assets/` 读取这些文件。独立运行的 Bot 不经过 Core，因此不会复制。

组件工程的写法见[普通 Go 构建的组件资源](https://alonabot.github.io/docs/tutorial/embedded#普通-go-构建的组件资源)。
