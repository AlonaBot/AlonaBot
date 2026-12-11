# AlonaBot 设计导读

本目录按「组件 → 进程 → 协议 → 消息 → 状态 → 信任」的顺序说明现行设计及每个设计的原因，面向第一次阅读源码的开发者。
更新时机：核心机制变化时同步。

## 一句话概括

Core 是唯一的宿主和路由中心。平台接入（Adapter）、功能（插件）、AI（Agent）和管理界面（WebUI）都是可安装、可替换的组件，缺省各自运行在独立进程里，只通过 Core 和同一套协议通信。

## 组件与角色

| 角色 | 做什么 | 官方实现 | 进程 |
| --- | --- | --- | --- |
| Core | 启停组件、身份与权限、事件派发、发送消息、媒体、配置、调度、存储代次、管理 API | 本仓库 | 一个 |
| Adapter | 把一个平台的多个账号接入 Core，上报事件、执行发送与平台动作 | Telegram、OneBot 11 | 每个 Adapter 组件一个，进程内承载它的全部账号实例 |
| 插件（Plugin） | 注册命令、事件、Hook、服务、定时任务和 HTTP 路由 | echo、showcase | 每个插件一个 |
| Agent | 提供模型接入、会话和工具调用，运行方式与插件相同 | alonabot-agent | 一个 |
| WebUI | 管理界面的静态资源，可附带一个后台进程 | alonabot-webui | 只有静态资源时没有进程 |

组件包里的 `plugin.yaml` 声明角色、身份、版本与来源；Core 只经 [`contracts/manifest`](../../../contracts/manifest) 解析它。组件的 Go 代码只依赖公共 SDK（[`sdk/`](../../../sdk)）和协议包，不 import Core 内部实现。

**为什么**：平台、功能和 AI 的变化速度不同，拆成独立组件后可以单独发布、单独升级，也可以换成社区实现，Core 只需要保持协议稳定。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`process-model.md`](process-model.md) | 组件进程、两种传输、休眠与同进程模式 |
| [`protocol-session.md`](protocol-session.md) | 协议定义、握手与 Session |
| [`events-routing.md`](events-routing.md) | 身份、分发顺序、匹配与菜单、服务调用和发布订阅 |
| [`state-generations.md`](state-generations.md) | 状态归属、代次与候选更新流程 |
| [`trust-boundary.md`](trust-boundary.md) | 插件、插件页面、平台用户与管理入口的信任边界 |
| [`glossary.md`](glossary.md) | 项目领域词的唯一出处 |
