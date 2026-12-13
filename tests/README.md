# Core 端到端测试

`e2e/` 通过真实 CLI、Session、SQLite 和文件系统验证 Core 生命周期、管理、开发与恢复流程。独立 `go.mod` 保持端到端测试单独执行，Core 使用当前 checkout；协议协作进程从根 module 构建，复用 Core/SDK 已锁定的依赖。

执行命令统一见[开发指南](../docs/agent/development/official-components.md#官方组件开发)。

Core 装配与 Agent 角色路由不再提交测试，改用本地对抗测试验证，见[测试提交规则](../docs/agent/standards/tests.md#测试提交规则)。测试与验证入口遵循[架构依赖方向](../docs/agent/architecture/dependencies.md#依赖方向)；上层应用的业务测试在各自仓库维护。

发行首次运行检查通过 `ALONABOT_RELEASE_DIR` 消费纯 Core 归档，验证空组件清单、登录、凭证重启持久化与正常退出；普通测试不重建发行包。

平台与恢复工具复用 `e2e/` 中的场景，入口见 [scripts/platform](../scripts/platform/README.md) 与 [scripts/scenarios](../scripts/scenarios/README.md)。本目录测试使用独立临时数据和本地模拟服务。
