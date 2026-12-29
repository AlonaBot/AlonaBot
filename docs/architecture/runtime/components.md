# 组件页面与资源

本页说明组件页面、WebUI 公共页面套件、配置示例图片和更新日志的构建、安装与读取职责。
更新时机：页面声明方式、公共页面套件的所有者或配置页面准入规则变化时；资源校验的阶段、所有者或读取端点变化时。

## 组件页面

### 页面声明

`contracts/manifest` 解析[页面清单](../../reference/management/components/package-info.md#组件页面加载)。`pluginkit` 收录目录并检查入口和图标，`packages` 在解包后复查。`internal/api/packages` 从已启用的安装记录和清单生成页面列表，按页面 ID 翻译标题。读取文件时在包锁内核对启用状态和发布代次，复用静态文件检查，绕开组件代理和唤醒流程。`examples/plugins/showcase` 演示静态页面与独立的数据接口。

开发模式监控页面目录，构建成功后由 runtime 发布新资源根和代次。库模式由 `component.FromFS` 保留页面所在的文件系统。两者都从同一份开发描述读取清单、翻译和文件。`httpproxy` 负责业务路由并清理跨域授权响应头及 trailer。

### 公共页面套件

公共页面套件及资源列表归 WebUI：WebUI 经现有鉴权代理读取扩展 HTML，在业务脚本前注入自己选择的样式和有序公共脚本，再以 `srcDoc` 放入沙箱 iframe。Core 按当前 WebUI 的静态目录提供任意资源；文件名与资源数量由 WebUI 决定。

WebUI 保留 `window.AlonaBot`、公共 CSS 类名、`--ab-*` 令牌及 `alonabot.plugin` 消息契约。装配时以原页面 URL 解析并保留 `<base>`，业务资源按原地址加载，页面从 `document.baseURI` 读取有效地址。沙箱、父桥与全局搜索由 WebUI 负责；扩展保留自身 HTML、业务脚本、样式与数据接口。

### Agent 页面

Agent 通过清单提供静态页面，页面经 WebUI 公共套件调用人格、MCP、技能、记忆和用户任务等业务接口，见[管理 API](../../reference/management/api.md#管理-api)。

普通与定时轮次读取当前人格提示；技能采用轮次快照；MCP gate 协调状态、重连与停止锁存，Session 结束通知按身份隔离并保留最近工具目录。动态任务通过既有 SDK List/Cancel 管理。Agent 页面数据的保存位置见[状态归属](../state-ownership.md)。

## 组件资源校验

SDK 侧的组件资源见[普通 Go 构建的组件资源](https://alonabot.github.io/docs/tutorial/embedded#普通-go-构建的组件资源)。

### 配置示例图片

配置回复示例沿用现有依赖方向：`contracts/configschema` 检查示例、字段引用与翻译的对应关系，并通过 `Schema.ExampleImages()` 返回去重排序的图片路径；`contracts/i18n` 检查通用词典中示例覆盖的结构与文案类型。`internal/core/build/pluginkit` 校验两种配置 schema 引用的图片并收集到资源快照，`internal/core/packages` 在安装和更新时复核。`internal/api/configuration` 按 Active 代次的已提交 Journal 选包，只通过认证后的 GET/HEAD 提供包中 `plugin_config_schema.json` 引用的图片。

### 组件 changelog

组件 changelog由 `internal/core/build/pluginkit` 在 `check`、`build`、`pack` 的资源扫描中校验，`pack` 保留文件原文；`internal/core/packages` 在安装包解压后复核。`internal/api/changelog` 通过 `internal/core/changelog` 为 `GET /api/v1/packages/{id}/changelog` 读取当前安装包，并为 `GET /api/v1/core/changelog` 读取由 `changelog/v<SemVer>/{en,zh-CN}.md` 生成并编入 Core 的 `changelog_core.go`。

### 普通构建的 Assets 目录

普通 Go 构建的组件通过 `component.Metadata.Assets` 提供资源时，Core 在组件数据目录内刷新带所有权标记的资源目录，`component.PackageDir(ctx)/assets` 指向本次启动的文件。Assets 只接受普通文件和目录；独立运行的 Bot 不经 Core 释放 Assets。
