# AlonaBot 设计导读

本目录按「组件 → 进程 → 协议 → 消息 → 状态 → 信任」的顺序说明现行设计及每个设计的原因，面向第一次阅读源码的开发者。
更新时机：核心机制变化时同步。

## 一句话概括

Core 是唯一的宿主和路由中心。平台接入（Adapter）、功能（插件）、AI（Agent）和管理界面（WebUI）都是可安装、可替换的组件，缺省各自运行在独立进程里，只通过 Core 和同一套协议通信。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`component-roles.md`](component-roles.md) | Core、Adapter、插件、Agent 与 WebUI 的角色及拆分原因 |
| [`process-model.md`](process-model.md) | 组件进程、两种传输、休眠与同进程模式 |
| [`protocol-session.md`](protocol-session.md) | 协议定义、握手与 Session |
| [`events-routing.md`](events-routing.md) | 身份、分发顺序、命令消费与 Hook 边界 |
| [`plugin-communication.md`](plugin-communication.md) | 插件之间的服务调用与发布订阅 |
| [`state-generations.md`](state-generations.md) | 状态归属、代次与候选更新流程 |
| [`trust-boundary.md`](trust-boundary.md) | 插件、插件页面、平台用户与管理入口的信任边界 |
| [`glossary.md`](glossary.md) | 项目领域词的唯一出处 |
