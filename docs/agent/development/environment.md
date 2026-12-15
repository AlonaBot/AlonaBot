# 准备环境与 CLI 版本

本页列出构建与调试所需的工具及其版本要求，面向刚克隆仓库、准备第一次构建的贡献者。
更新时机：工具链版本要求或 CLI 版本查询方式变化时。

## 准备环境

| 工具 | 版本 | 何时需要 |
| --- | --- | --- |
| Go | 1.27.1，见 `go.mod` | Go 开发与组件构建 |
| protoc | 36.0，输出 `libprotoc 36.0` | 修改 `.proto` 后重新生成 |
| protoc-gen-go | v1.36.12，由 `go.mod` 的 `tool` 指令管理 | 协议生成，不需要全局安装 |
| Node | 26.5.1，见 WebUI 仓库 `package.json` | 官方 WebUI 前端开发 |
| npm | 随 Node 提供 | 按前端锁文件安装依赖 |

macOS 开发使用 asdf 管理 Go 与 Node。其他平台也需选择与上述版本相符的工具链。只改文档时无需准备全部运行时。

```fish
git clone https://github.com/AlonaBot/AlonaBot.git
cd AlonaBot
go mod download
go build -o bin/alonabot ./cmd/alonabot
```

## 运行示例

直接运行已有示例可以复用仓库的 module 与资源，无需创建外部工程或模型凭据：

```fish
bin/alonabot run ./examples/plugins/lifecycle --data-dir ./data
```

在同一个终端输入 `/ping`，预期回复 `pong`；Ctrl-C 正常停止。

要并行运行多个 Core，为每个实例选择独立数据目录与监听端口。首次管理认证和监听设置见[管理认证](../../reference/management/authentication.md)与[HTTP 入口与路由](../../reference/management/http-entry.md)。

示例的 `/ping` 已显式调用 `.Menu()`，支持菜单的 Adapter 自动按聊天发布；未标记命令仍可调用。手动接管见[命令菜单](https://alonabot.github.io/docs/tutorial/commands#平台命令菜单)。

## 编辑器工具

开发插件时，`gopls` 须由 Go 1.27 或更新版本构建。较早构建的 `gopls` 会误报 `method must have no type parameters`。

## 查询 CLI 版本

构建 CLI 后运行 `bin/alonabot --version`。普通源码构建输出两行：

```text
alonabot version dev
https://github.com/AlonaBot/AlonaBot
```

发布构建通过 `-ldflags` 注入版本号和 UTC 构建日期，例如：

```fish
go build -ldflags '-X main.version=v0.3.0 -X main.buildDate=2026-11-23' -o bin/alonabot ./cmd/alonabot
bin/alonabot --version
```

```text
alonabot version 0.3.0 (2026-11-23)
https://github.com/AlonaBot/AlonaBot/releases/tag/v0.3.0
```

版本号可带或省略前导 `v`，显示时统一省略，Release 地址统一带 `v`。未注入日期时省略括号日期。`--version` 向 stdout 输出并以退出码 0 结束，在调优参数解析和 Core 启动之前返回。发行脚本自动注入版本号与日期，同时保留现有 Core 管理 API 的版本注入。
