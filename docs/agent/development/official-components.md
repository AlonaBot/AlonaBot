# 官方组件开发

组件源码与 Go/npm 锁文件维护在各自仓库：

| 组件 | 开发入口 |
| --- | --- |
| WebUI | [源码开发](https://github.com/AlonaBot/alonabot-webui/blob/main/docs/development.md) |
| Agent | [alonabot-agent](https://github.com/AlonaBot/alonabot-agent) |
| Telegram | [alonabot-adapter-telegram](https://github.com/AlonaBot/alonabot-adapter-telegram) |
| OneBot 11 | [alonabot-adapter-onebot11](https://github.com/AlonaBot/alonabot-adapter-onebot11) |

在组件工程执行 `alonabot check .`、`alonabot run .` 或 `alonabot pack .`。本仓 Core 与 SDK 共用根 module；`tests/go.mod` 独立运行 Core CLI 端到端测试。全部测试与验证入口遵循[架构依赖方向](../architecture/dependencies.md#依赖方向)，上层应用的业务测试在其所属仓库运行。

`tests/go.mod` 的 Core 依赖声明为占位版本 `v0.0.0`，通过 `replace => ..` 使用当前 checkout，不查询远端版本，也不改写 `go.mod`。

```fish
uv run --no-project python scripts/integration.py
# 按改动选择 CLI 测试：
uv run --no-project python scripts/integration.py --run '^TestDevelopmentConsole$' --race
# Core 的 Agent 角色路由与选项来源：
go test -race ./internal/app/integration -run '^TestAgentServiceRouting$'
```

整合入口运行 `tests/e2e`，协作方来自本仓示例和测试源码。Core 装配集成测试直接通过 `go test ./internal/app/integration` 运行，Agent 角色测试使用最小 SDK 组件验证别名定位、调用身份和私有选项。整合发行单独选用正式组件资产；`cmd/alonabot` 只保留正式命令。
