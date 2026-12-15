# 源码开发

本目录说明开发环境、命令、代码生成与验证方法，面向要构建、调试或提交 Core、SDK 与官方组件改动的贡献者。
更新时机：工具链、生成流程、CI 或验证方式变化时。

从源码运行一个插件，再按改动范围进入 Core、SDK、Adapter、Agent 或 WebUI。贡献流程见[贡献指南](../../../CONTRIBUTING.zh-CN.md)，模块与数据所有者见[架构地图](../architecture/README.md)；管理端点与运行机制见[管理参考](../reference/management/README.md)。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`environment.md`](environment.md) | 工具链准备与 CLI 版本查询 |
| [`dependency-approval.md`](dependency-approval.md) | 锁定版本与直接依赖的允许用途 |
| [`official-components.md`](official-components.md) | 官方组件仓库的开发与测试 |
| [`codegen.md`](codegen.md) | Protobuf、生成器与 changelog 的重新生成 |
| [`verification.md`](verification.md) | 提交前钩子与按改动选择的检查 |
| [`github-actions.md`](github-actions.md) | CI 工作流与各项检查 |
| [`local-run.md`](local-run.md) | 构建、开发运行与热部署 |
| [`rendering.md`](rendering.md) | 从 HTML、Markdown 和模板生成图片，交给媒体 SDK 发送 |
| [`route-registration.md`](route-registration.md) | 参数推导与回调类型 |
| [`callback-contexts.md`](callback-contexts.md) | 各回调的 Context 类型与可用操作 |
| [`config-changes.md`](config-changes.md) | 热重载配置与 OnConfigChanged |
| [`upgrade-v0.6.md`](upgrade-v0.6.md) | 从 v0.5 及更早版本升级到 v0.6 的代码、CLI 与管理 API 迁移 |
