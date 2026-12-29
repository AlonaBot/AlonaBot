# 依赖管理

本页列出 Core、SDK 与官方组件可以使用的第三方模块及其用途，面向想新增依赖或扩大依赖范围的贡献者。
更新时机：批准新的依赖、改变已有依赖的用途或链接范围时。

新增依赖，或让更多程序链接已有依赖之前，先说明为什么需要、有哪些替代方案，等维护者批准。

版本由 `go.mod` 与 `go.sum` 锁定。官方组件各自维护自己的 module，WebUI 另有 `package-lock.json`。

## Core 与 SDK

| 模块 | 允许用途 |
| --- | --- |
| `google.golang.org/protobuf` | 协议 |
| `golang.org/x/sys` | 操作系统能力 |
| `golang.org/x/text` | 管理 API 按请求语言选择文案 |
| `github.com/google/jsonschema-go` | JSON Schema |
| `github.com/Masterminds/semver/v3` | `contracts/manifest` 检查版本范围，安装预览比较版本 |
| `go.yaml.in/yaml/v3` | manifest、技能元数据等 YAML |
| `github.com/yuin/goldmark` | `contracts/markdown` 解析 CommonMark 与删除线，`scripts/doccheck` 解析文档 |
| `gorm.io/gorm`、`github.com/libtnb/sqlite`、`modernc.org/sqlite` | Core 的 SQLite 数据库，以及按需导入的 `sdk/sqlitedb`、`sdk/gormdb` 与 `sdk/kv` |
| `github.com/spf13/cobra` 及其依赖 `pflag`、`mousetrap` | CLI |
| `github.com/mattn/go-isatty` | 识别终端 |
| `github.com/AlonaBot/htmlrender`、`github.com/yuin/goldmark/v2` | `sdk/render` 的 HTTP 请求与素材装配 |

GORM 直接使用上游的 `gorm.io/gorm`，不使用分支版本。

## 官方组件

| 模块 | 允许用途 |
| --- | --- |
| `github.com/modelcontextprotocol/go-sdk` | Agent 的 MCP 客户端 |
| `github.com/openai/openai-go/v3`、`github.com/anthropics/anthropic-sdk-go/v2` | Agent 的模型接入，不导入 Azure、Bedrock、Vertex 等厂商子包 |
| `github.com/coder/websocket` | OneBot 11 与 QQ Adapter 的连接 |
| `golang.org/x/image` | Agent 与 Builtin 处理图片 |

WebUI 前端使用 React、Vite、TypeScript、Vitest、Lucide、dnd-kit 和 Radix。Recharts 已经批准，尚未使用。DOM 测试环境和 Testing Library 需要另行批准。JetBrains Mono 字体按 SIL OFL 1.1 许可分发。

## 链接范围

一个模块出现在 `go.mod` 中，不代表所有程序都可以链接它：

| 程序 | 可以链接 |
| --- | --- |
| Core 可执行文件 | [Core 与 SDK](#core-与-sdk) 表中除 htmlrender 和 Goldmark v2 以外的模块，以及它们的间接依赖 |
| SDK 根包 | protobuf、x/sys、jsonschema-go、semver、yaml、Goldmark v1 |
| 普通插件 | 与 SDK 根包相同。导入 `sdk/sqlitedb`、`sdk/kv` 时增加 SQLite，导入 `sdk/gormdb` 时增加 GORM，导入 `sdk/render` 时增加 htmlrender 与 Goldmark v2 |

模型 SDK、MCP 和平台连接库只由对应的官方组件链接。

审查时查看实际链接的模块：

```fish
go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}' ./cmd/alonabot ./sdk | sort -u
```

组件的 build、pack 和开发构建使用组件自己的 `go.mod` 与 `go.sum`，不改用 Core 锁定的版本。
