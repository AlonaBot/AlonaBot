# 准备环境与 CLI 版本

本页列出构建与调试需要的工具，面向刚克隆仓库、准备第一次构建的贡献者。
更新时机：工具版本要求或 CLI 版本的显示方式变化时。

## 准备环境

| 工具 | 版本 | 什么时候需要 |
| --- | --- | --- |
| Go | 1.27.5，见 `go.mod` | 修改 Go 代码，构建组件 |
| protoc | 36.0，输出 `libprotoc 36.0` | 修改 `.proto` 后重新生成 |
| uv | 不限 | 运行 `scripts/` 中的 Python 脚本，例如端到端测试 |
| Node 与 npm | 26.5.1，见 WebUI 仓库的 `package.json` | 修改 WebUI |

只改文档时只需要 Go，用来运行文档检查。macOS 上用 asdf 管理 Go 与 Node。提交钩子还需要 pre-commit 和 golangci-lint，见[安装提交钩子](../../CONTRIBUTING.zh-CN.md#安装提交钩子)。

```fish
git clone https://github.com/AlonaBot/AlonaBot.git
cd AlonaBot
go build -o bin/alonabot ./cmd/alonabot
```

编译完成后，按[开发运行](local-run.md)运行一个示例。

`gopls` 需要由 Go 1.27 或更新版本构建，否则会误报 `method must have no type parameters`。

## 查询 CLI 版本

`bin/alonabot --version` 不启动 Core。从源码构建时输出：

```text
alonabot version dev
https://github.com/AlonaBot/AlonaBot
```

发布构建显示版本号与日期，见[版本注入](releasing.md#版本注入)。
