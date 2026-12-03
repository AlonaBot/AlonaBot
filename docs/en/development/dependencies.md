# Dependency management

Core uses versions locked in `go.mod`/`go.sum`; official components maintain their own modules/locks, and WebUI also has `package-lock.json`. Before adding dependencies or expanding linkage, explain necessity/alternatives and await maintainer approval. Approved uses of direct dependencies:

| Module | Approved use |
| --- | --- |
| protobuf, x/sys, google/jsonschema-go | Protocol, OS facilities, Schema; SDK root also links Goldmark through the message model |
| github.com/yuin/goldmark v1.7.16 | Approved CommonMark/strikethrough parsing in `contracts/markdown`, shared by Core send/edit and SDK `MarkdownSegment.PlainText()` |
| modernc.org/sqlite, libtnb/sqlite, GORM | Core state database and optionally imported SQLite/GORM SDK packages |
| go.yaml.in/yaml/v3 | Manifests, skill metadata and other YAML |
| Cobra, pflag, go-isatty; mousetrap on Windows | CLI/terminal detection |
| modelcontextprotocol/go-sdk | Official Agent MCP client |
| openai-go/v3, anthropic-sdk-go/v2 | Agent Providers; no vendor subpackages such as Azure/Bedrock/Vertex |
| coder/websocket | OneBot 11 Adapter; Agent's transitive usage remains under the current lockfile |

Core executables may link modules needed for protocol, Goldmark, SQLite/GORM, yaml, x/sys, Schema and CLI. Model SDKs, MCP and platform clients belong to their components. Plugins link GORM only when importing `sdk/gormdb`. Inspect actual linkage during review:

```fish
go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}' ./cmd/alonabot ./sdk | sort -u
```

Frontend locks React, Vite, TypeScript, vitest, Lucide, dnd-kit and Radix. Recharts is approved but absent from the current lockfile. DOM testing environments/Testing Library require separate approval. JetBrains Mono static fonts are distributed under SIL OFL 1.1.

## GORM source

GORM uses upstream `gorm.io/gorm v1.31.2`, locked by each module's `go.mod`.

Separate-component build/pack/development builds use the author's main module go.mod/go.sum; library mode uses the author module directly. Release GORM components' build-info lists actual module versions.
