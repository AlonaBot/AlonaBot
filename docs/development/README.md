# 源码开发

本目录说明怎样准备环境、运行、生成代码、验证和发布，面向构建、调试或提交 Core、SDK 与官方组件改动的贡献者。
更新时机：新增、改名或删除本目录的页面时。

贡献流程见[贡献指南](../../CONTRIBUTING.zh-CN.md)，改动该放在哪个模块见[架构地图](../architecture/README.md)。用 SDK 写组件，或把 Core 嵌入自己的程序，见[组件开发文档](https://alonabot.github.io/docs/tutorial/project)。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`environment.md`](environment.md) | 需要的工具与版本，编译 CLI |
| [`local-run.md`](local-run.md) | 用源码构建的 CLI 运行示例与开发中的组件 |
| [`official-components.md`](official-components.md) | 官方组件仓库，用本地 Core 构建组件，端到端测试 |
| [`codegen.md`](codegen.md) | 重新生成 Protobuf 代码与内嵌的更新日志 |
| [`dependency-approval.md`](dependency-approval.md) | 新增依赖的批准流程与现有依赖的允许用途 |
| [`verification.md`](verification.md) | 提交前钩子，按改动选择检查 |
| [`github-actions.md`](github-actions.md) | CI 在什么时候运行哪些检查 |
| [`releasing.md`](releasing.md) | 发行说明、归档、镜像与发布步骤 |
