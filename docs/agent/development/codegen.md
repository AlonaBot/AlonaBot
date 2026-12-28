# 代码生成

只修改 `.proto`、生成器或 changelog 源文件，随后重新生成：

```fish
go generate ./...
```

## 协议

协议源文件位于 `contracts/proto/alonabot/v1/`，`go_package` 统一为 `github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1`。生成器核对 protoc 版本后重新生成 `contracts/pb/`，protoc-gen-go 通过 `go tool` 定位。

## 更新日志

生成器按语言原样拼接 `changelog/v<SemVer>/{en,zh-CN}.md` 正式文件，写入 `internal/api/changelog/changelog_core.go`；API 从文件内标题提取版本与日期。一同交付源文件与生成内容。日常条目的位置与发行时的整理步骤见[发行维护](../releasing.md#固定源码与发行说明)。
