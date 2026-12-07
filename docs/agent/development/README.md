# 源码开发

从源码运行一个插件，再按改动范围进入 Core、SDK、Adapter、Agent 或 WebUI。贡献流程见[贡献指南](../../../CONTRIBUTING.zh-CN.md)，模块与数据所有者见[架构地图](../architecture/README.md)。本文维护开发环境、命令和验证方法；管理端点与运行机制见[管理参考](../reference/management/README.md)，安装与运行机器人见[用户文档](https://alonabot.github.io/docs/usage/install)。

## Agent、流式服务与生命周期 API

[完整参数、能力状态、八阶段钩子与 Goal 恢复契约](../reference/agent/README.md)。

## 本目录

- [准备环境与 CLI 版本](environment.md)：工具链准备与 CLI 版本查询
- [依赖管理](dependencies.md)：锁定版本与直接依赖的允许用途
- [官方组件开发](official-components.md)：官方组件仓库的开发与测试
- [代码生成](codegen.md)：Protobuf、生成器与 changelog 的重新生成
- [验证改动](verification.md)：提交前钩子与按改动选择的检查
- [GitHub Actions](github-actions.md)：CI 工作流与各项检查
- [开发运行与热部署](dev-run.md)：构建、开发运行与热部署
- [渲染图片](rendering.md)：从 HTML、Markdown 和模板生成图片，交给媒体 SDK 发送
- [登记命令、消息匹配和定时任务](route-registration.md)：参数推导、回调类型与迁移
- [按回调选择 Context](contexts.md)：各回调的 Context 类型与可用操作
- [协议与会话行为](protocol-behavior.md)：协议版本、帧、会话与调用行为
- [运行中的配置变更](config-changes.md)：热重载配置与 OnConfigChanged
