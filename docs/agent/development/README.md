# 源码开发

本目录说明开发环境、命令、代码生成与验证方法，面向要构建、调试或提交 Core、SDK 与官方组件改动的贡献者。
更新时机：工具链、生成流程、CI 或验证方式变化时。

从源码运行一个插件，再按改动范围进入 Core、SDK、Adapter、Agent 或 WebUI。贡献流程见[贡献指南](../../../CONTRIBUTING.zh-CN.md)，模块与数据所有者见[架构地图](../architecture/README.md)；管理端点与运行机制见[管理参考](../../reference/management/README.md)，组件作者的 SDK 用法见[组件开发文档](https://alonabot.github.io/docs/tutorial/project)。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`environment.md`](environment.md) | 工具链准备与 CLI 版本查询 |
| [`dependency-approval.md`](dependency-approval.md) | 锁定版本与直接依赖的允许用途 |
| [`official-components.md`](official-components.md) | 官方组件仓库的开发、本地 Core 构建与测试 |
| [`codegen.md`](codegen.md) | Protobuf、生成器与 changelog 的重新生成 |
| [`verification.md`](verification.md) | 提交前钩子、按改动选择的检查与已有测试入口 |
| [`github-actions.md`](github-actions.md) | CI 工作流与各项检查 |
| [`local-run.md`](local-run.md) | 构建、开发运行、热部署与 `plugintest` 插件测试 |
| [`embedded-core.md`](embedded-core.md) | 在 Go 程序中嵌入运行 Core 与挂载 HTTP |
| [`upgrade-v0.7.md`](upgrade-v0.7.md) | 从 v0.6 迁移 SDK 包名、调用入口和 Agent 服务 |
| [`upgrade-v0.6.md`](upgrade-v0.6.md) | 从 v0.5 及更早版本升级到 v0.6 的代码、CLI 与管理 API 迁移 |
| [`upgrade-component-protocol-3.md`](upgrade-component-protocol-3.md) | 从组件协议 2.0 成套升级，迁移 Adapter SDK 和 Agent 动作权限 |
