# 组件页面与资源

本页说明组件对外提供的两类内容：HTTP 页面的声明、WebUI 公共页面套件的装配、Adapter 账号配置页面与 Agent 管理页面的分工，以及组件包中配置示例图片与 changelog 在构建、安装和管理读取各阶段由哪个模块校验与提供，面向修改组件页面、页面代理、WebUI 页面装配、资源扫描或包资源端点的贡献者。
更新时机：页面声明方式、公共页面套件的所有者或配置页面准入规则变化时；资源校验的阶段、所有者或读取端点变化时。

## 组件页面

### 页面声明

组件用 `owner.HTTP(method, path).Handle(handler)` 声明 HTTP 路由，`PageTitle(title)` 为路由登记页面目录标题，`PageIcon(svg)` 设置导航图标。子插件路由沿用根插件的 URL 前缀；Adapter 在每次 Session 启动时通过 `RegisterHTTP(web.Registrar)` 登记路由。`examples/plugins/showcase` 演示页面声明与公共 API。

### 公共页面套件

公共页面套件及资源列表归 WebUI：WebUI 经现有鉴权代理读取扩展 HTML，在业务脚本前注入自己选择的样式和有序公共脚本，再以 `srcDoc` 放入沙箱 iframe。Core 按当前 WebUI 的静态目录提供任意资源；文件名与资源数量由 WebUI 决定。

WebUI 保留 `window.AlonaBot`、公共 CSS 类名、`--ab-*` 令牌及 `alonabot.plugin` 消息契约。装配时以原页面 URL 解析并保留 `<base>`，业务资源按原地址加载，页面从 `document.baseURI` 读取有效地址。沙箱、父桥与全局搜索由 WebUI 负责；扩展保留自身 HTML、业务脚本、样式与数据接口。

### Adapter 账号配置页面

Adapter 账号配置页面以 `RouteDescriptor.page_purpose = "instance_config"` 声明。`host.Prepare` 在提交注册前按安装角色调用 `contracts/validate`，只接纳每个 Adapter 的一条带标题、要求管理会话的 GET 配置页面；`manage` 在组件列表发布 `purpose`。

页面跟随组件 Session，账号实例停止时仍可使用。WebUI 经 `config.context` 提供当前表单上下文，接收 `config.complete` 的补丁后沿用现有保存流程（[账号配置页面](https://alonabot.github.io/docs/develop/adapter-http#账号配置页面)）。

### Agent 页面

[Agent pages.go](https://github.com/AlonaBot/alonabot-agent/blob/main/internal/agent/pages.go) 经 WebUI 公共页面套件与普通管理 HTTP 路由提供人格、MCP、技能、记忆、用户任务及嵌入资源，接口见 [管理 API](../../../reference/management/api.md#管理-api)。

普通与定时轮次读取当前人格提示；技能采用轮次快照；MCP gate 协调状态、重连与停止锁存，Session 结束通知按身份隔离并保留最近工具目录。动态任务通过既有 SDK List/Cancel 管理。Agent 页面数据的保存位置见[状态归属](../state-ownership.md)。

## 组件资源校验

SDK 侧的组件资源见[普通 Go 构建的组件资源](https://alonabot.github.io/docs/tutorial/embedded#普通-go-构建的组件资源)。

### 配置示例图片

配置回复示例沿用现有依赖方向：`contracts/configschema` 检查示例、字段引用与翻译的对应关系，并通过 `Schema.ExampleImages()` 返回去重排序的图片路径；`contracts/i18n` 检查通用词典中示例覆盖的结构与文案类型。`internal/pluginkit` 校验两种配置 schema 引用的图片并收集到资源快照，`internal/core/packages` 在安装和更新时复核。`internal/core/manage` 按 Active 代次的已提交 Journal 选包，只通过认证后的 GET/HEAD 提供包中 `plugin_config_schema.json` 引用的图片。

### 组件 changelog

组件 changelog由 `internal/pluginkit` 在 `check`、`build`、`pack` 的资源扫描中校验，`pack` 保留文件原文；`internal/core/packages` 在安装包解压后复核。`internal/core/manage` 通过 `GET /api/v2/packages/{id}/changelog` 读取当前安装包，通过 `GET /api/v2/core/changelog` 读取由 `changelog/v<SemVer>/{en,zh-CN}.md` 生成并编入 Core 的 `changelog_core.go`。

### 普通构建的 Assets 目录

普通 Go 构建的组件通过 `component.Metadata.Assets` 提供资源时，Core 在组件数据目录内刷新带所有权标记的资源目录，`component.PackageDir(ctx)/assets` 指向本次启动的文件。Assets 只接受普通文件和目录；独立运行的 Bot 不经 Core 释放 Assets。
