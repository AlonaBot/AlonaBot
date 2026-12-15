# Core 管理 API 与运行机制

本目录说明管理端点、认证、设置语义、组件安装与源码构建、休眠、日志与追踪等运行管理契约，面向 WebUI、CLI、组件开发者与 Core 贡献者。
更新时机：新增、改名或删除本目录的页面时。

| 页面 | 内容 |
| --- | --- |
| [`api.md`](api.md) | 管理 API 的基址、错误、端点索引与 Core 身份端点 |
| [`authentication.md`](authentication.md) | 请求认证、登录会话与管理令牌 |
| [`settings.md`](settings.md) | Core 设置文件的读取、校正与写回 |
| [`http-entry.md`](http-entry.md) | HTTP 入口、插件与 Adapter 路由、容器监听 |
| [`network-proxy.md`](network-proxy.md) | Core 与组件的出站代理 |
| [`tuning.md`](tuning.md) | 调优参数的查看与覆盖 |
| [`render-settings.md`](render-settings.md) | 渲染服务地址与凭据 |
| [`config-updates.md`](config-updates.md) | 组件配置的保存、校正、应用与修订 |
| [`installation.md`](installation.md) | 组件安装、启停、代次与协议升级 |
| [`source-build.md`](source-build.md) | 从源码构建组件 |
| [`mirrors.md`](mirrors.md) | GitHub API 基址与归档下载镜像 |
| [`component-store.md`](component-store.md) | WebUI 组件商店 |
| [`package-info.md`](package-info.md) | 更新日志、包资源与组件页面 |
| [`webui-backend.md`](webui-backend.md) | WebUI 后台路由 |
| [`adapter-instances.md`](adapter-instances.md) | Adapter 实例与实例配置 |
| [`profiles.md`](profiles.md) | 配置文件、会话指派与会话访问 |
| [`command-policies.md`](command-policies.md) | 命令策略 |
| [`tool-policies.md`](tool-policies.md) | 工具与托管操作策略 |
| [`plugin-data.md`](plugin-data.md) | 插件会话记录与数据浏览清理 |
| [`message-history.md`](message-history.md) | Profile 消息归档策略 |
| [`hibernation.md`](hibernation.md) | 插件休眠的准入、唤醒与策略 |
| [`logs.md`](logs.md) | 日志正文、摘要、级别与调用追踪采集 |
| [`traces.md`](traces.md) | 追踪查询与实时更新 |
| [`debug.md`](debug.md) | Adapter 调试调用与事件注入 |
| [`diagnostics.md`](diagnostics.md) | 诊断包导出 |
