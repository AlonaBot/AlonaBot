# 官方组件开发

本页说明官方组件在哪里、怎样用尚未发布的 Core 构建它们，以及怎样运行端到端测试，面向同时修改 Core 与官方组件的贡献者。
更新时机：官方组件仓库、本地构建方式或端到端测试入口变化时。

每个官方组件在自己的仓库中维护源码、依赖锁文件和业务测试：

| 组件 | 仓库 |
| --- | --- |
| Agent | [alonabot-agent](https://github.com/AlonaBot/alonabot-agent) |
| WebUI | [alonabot-webui](https://github.com/AlonaBot/alonabot-webui) |
| Telegram | [alonabot-adapter-telegram](https://github.com/AlonaBot/alonabot-adapter-telegram) |
| OneBot 11 | [alonabot-adapter-onebot11](https://github.com/AlonaBot/alonabot-adapter-onebot11) |
| QQ | [alonabot-adapter-qq](https://github.com/AlonaBot/alonabot-adapter-qq) |
| Builtin | [alonabot-plugin-builtin](https://github.com/AlonaBot/alonabot-plugin-builtin) |
| Web Search | [alonabot-plugin-websearch](https://github.com/AlonaBot/alonabot-plugin-websearch) |

清单以 [`official.yaml`](../../internal/core/trust/official.yaml) 为准。在组件仓库中运行 `alonabot check .`、`alonabot run .` 或 `alonabot pack .`。

## 用未发布的本地 Core 构建组件

组件需要尚未发布的 SDK 时：

- **`test`、`build`、`check`**：创建临时的 `go.work`，把组件和本地 Core 放在一起。
- **`pack`**：不使用 `go.work`。把组件源码复制到临时目录，在副本的 `go.mod` 中添加指向本地 Core 的 `replace`，然后运行 `env GOWORK=off alonabot pack <临时目录>`。

组件仓库中的 `go.mod` 始终保留真实的 SDK 版本。

## Core CLI 端到端测试

`tests/` 是独立的 module，用 `replace => ..` 引用当前检出的 Core。它启动真实的 CLI，协作的组件来自本仓库的示例和测试源码。

```fish
# 运行全部用例
uv run --no-project python scripts/integration.py

# 只运行指定用例
uv run --no-project python scripts/integration.py --run '^TestDevelopmentConsole$' --race
```

启动完整 Core 来验证装配或 Agent 角色路由的测试写成本地测试，不提交，见[测试提交规则](../standards/tests.md#测试提交规则)。
