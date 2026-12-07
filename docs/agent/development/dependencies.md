# 依赖管理

Core 使用 `go.mod`、`go.sum` 中的锁定版本；官方组件各自维护 module 与锁文件，WebUI 另有 `package-lock.json`。新增依赖或扩大链接范围前，说明必要性和替代方案，等待维护者批准。当前直接依赖的允许用途如下：

| 模块 | 允许用途 |
| --- | --- |
| protobuf、x/sys、google/jsonschema-go | 协议、操作系统能力及 Schema；SDK 根包还通过消息模型链接下述 Goldmark |
| github.com/yuin/goldmark v1.7.16 | 已批准用于 `contracts/markdown` 的 CommonMark 与删除线解析，供 Core 发送/编辑和 SDK `MarkdownSegment.PlainText()` 共用 |
| github.com/AlonaBot/htmlrender v0.1.0、github.com/yuin/goldmark/v2 v2.1.16 | 只由显式导入 `sdk/render` 的组件链接，供 HTTP 请求和素材装配使用。Core、SDK 根包和普通插件的链接范围保持原样 |
| modernc.org/sqlite、libtnb/sqlite、GORM | Core 状态库与按需导入的 SQLite/GORM SDK 包 |
| go.yaml.in/yaml/v3 | manifest、技能元数据等 YAML |
| Cobra、pflag、go-isatty；Windows 的 mousetrap | CLI、终端识别 |
| modelcontextprotocol/go-sdk | 官方 Agent 的 MCP 客户端 |
| openai-go/v3、anthropic-sdk-go/v2 | Agent Provider；不导入 Azure、Bedrock、Vertex 等厂商子包 |
| coder/websocket | OneBot 11 Adapter；Agent 依赖的传递使用随现行锁文件保留 |

Core 可执行文件允许链接协议、Goldmark、SQLite/GORM、yaml、x/sys、Schema 与 CLI 所需模块；模型 SDK、MCP 和平台连接客户端归对应组件。插件只在导入 `sdk/gormdb` 时链接 GORM。审查时核对实际链接范围：

```fish
go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}' ./cmd/alonabot ./sdk | sort -u
```

前端使用已锁定的 React、Vite、TypeScript、vitest、Lucide、dnd-kit 和 Radix；Recharts 已批准但尚未进入当前锁文件。DOM 测试环境和 Testing Library 需要另行批准。JetBrains Mono 静态字体按其 SIL OFL 1.1 许可分发。

## GORM 来源

GORM 直接使用上游 `gorm.io/gorm v1.31.2`，版本由各 module 的 `go.mod` 锁定。

独立组件的 build、pack 和开发构建沿用作者主 module 的 go.mod/go.sum，库模式直接使用作者 module。正式 GORM 组件的 build-info 列出实际使用的模块版本。
