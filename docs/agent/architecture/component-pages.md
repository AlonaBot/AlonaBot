# 组件页面

本页说明组件 HTTP 页面的声明、WebUI 公共页面套件的装配、Adapter 账号配置页面与 Agent 管理页面的分工，面向修改组件页面、页面代理或 WebUI 页面装配的贡献者。
更新时机：页面声明方式、公共页面套件的所有者或配置页面准入规则变化时。

## 页面声明

组件用 `owner.HTTP(method, path).Handle(handler)` 声明 HTTP 路由，`PageTitle(title)` 为路由登记页面目录标题。子插件路由沿用根插件的 URL 前缀；Adapter 在每次 Session 启动时通过 `RegisterHTTP(web.Registrar)` 登记路由。`examples/plugins/showcase` 演示页面声明与公共 API。

## 公共页面套件

公共页面套件及资源列表归 WebUI：WebUI 经现有鉴权代理读取扩展 HTML，在业务脚本前注入自己选择的样式和有序公共脚本，再以 `srcDoc` 放入沙箱 iframe。Core 按当前 WebUI 的静态目录提供任意资源；文件名与资源数量由 WebUI 决定。

WebUI 保留 `window.AlonaBot`、公共 CSS 类名、`--ab-*` 令牌及 `alonabot.plugin` 消息契约。装配时以原页面 URL 解析并保留 `<base>`，业务资源按原地址加载，页面从 `document.baseURI` 读取有效地址。沙箱、父桥与全局搜索由 WebUI 负责；扩展保留自身 HTML、业务脚本、样式与数据接口。

## Adapter 账号配置页面

Adapter 账号配置页面以 `RouteDescriptor.page_purpose = "instance_config"` 声明。`host.Prepare` 在提交注册前按安装角色调用 `contracts/validate`，只接纳每个 Adapter 的一条带标题、要求管理会话的 GET 配置页面；`manage` 在组件列表发布 `purpose`。

页面跟随组件 Session，账号实例停止时仍可使用。WebUI 经 `config.context` 提供当前表单上下文，接收 `config.complete` 的补丁后沿用现有保存流程（[账号配置页面](https://alonabot.github.io/docs/develop/adapter#账号配置页面)）。

## Agent 页面

[Agent pages.go](https://github.com/AlonaBot/alonabot-agent/blob/main/internal/agent/pages.go) 经 WebUI 公共页面套件与普通管理 HTTP 路由提供人格、MCP、技能、记忆、用户任务及嵌入资源，接口见 [管理 API](../../reference/management/api.md#管理-api)。

普通与定时轮次读取当前人格提示；技能采用轮次快照；MCP gate 协调状态、重连与停止锁存，Session 结束通知按身份隔离并保留最近工具目录。动态任务通过既有 SDK List/Cancel 管理。Agent 页面数据的保存位置见[状态归属](state-ownership.md)。
