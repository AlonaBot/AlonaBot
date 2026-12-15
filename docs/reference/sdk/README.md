# SDK 参考

本目录说明跨组件通用的 SDK 回调、登记入口、过滤、生命周期、平台定义与 Adapter 注册表契约，面向编写插件、Agent 与 Adapter 的组件作者。
更新时机：新增、改名或删除本目录的页面时。

| 页面 | 内容 |
| --- | --- |
| [`callback-contexts.md`](callback-contexts.md) | 各回调的 Context 类型、默认目标与回复配置 |
| [`package-index.md`](package-index.md) | 按能力查找 SDK 包 |
| [`registration.md`](registration.md) | 登记方式总表、声明函数与共享登记入口 |
| [`matchers.md`](matchers.md) | 消息匹配入口与组装器选项 |
| [`command-registration.md`](command-registration.md) | 命令回调、参数、可用性、命令组与菜单 |
| [`event-registration.md`](event-registration.md) | 消息、按钮、会话、账号事件与入站 Hook |
| [`task-registration.md`](task-registration.md) | 静态与动态定时任务 |
| [`tool-registration.md`](tool-registration.md) | 工具登记与可见性 |
| [`http-routes.md`](http-routes.md) | 插件与 Adapter 的 HTTP 路由 |
| [`message-filters.md`](message-filters.md) | MessageFilter 与 Rule |
| [`permissions.md`](permissions.md) | 权限集合与子插件缺省权限 |
| [`pubsub.md`](pubsub.md) | 插件间发布订阅 |
| [`continuations.md`](continuations.md) | 延续与等待下一条消息 |
| [`lifecycle.md`](lifecycle.md) | OnActivated 与 OnSleep |
| [`config-changes.md`](config-changes.md) | 热重载配置与 OnConfigChanged |
| [`tool-authorization.md`](tool-authorization.md) | 托管操作、工具策略与确认 |
| [`rendering.md`](rendering.md) | 从 HTML、Markdown 和模板生成图片 |
| [`platform-definitions.md`](platform-definitions.md) | 在共享包定义扩展格式、事件、动作与权限 |
| [`adapter-registry.md`](adapter-registry.md) | Adapter 注册表、Sender 与声明冻结 |
| [`adapter-http.md`](adapter-http.md) | Adapter 托管路由与独立 Bot 的 HTTP 入口 |
| [`component-resources.md`](component-resources.md) | 普通 Go 构建的组件资源与组件目录 |
| [`named-values.md`](named-values.md) | SDK 固定取值字段的具名枚举 |
