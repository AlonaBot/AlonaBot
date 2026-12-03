# Code generation

Edit only `.proto`, generator or changelog sources, then regenerate:

```fish
go generate ./...
```

Protocol sources are in `contracts/proto/alonabot/v1/`, all using `go_package` `github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1`. Generation checks protoc version, regenerates `contracts/pb/`, and locates protoc-gen-go through `go tool`.

Record daily changes in `changelog/unreleased/{en,zh-CN}.md`; during release preparation, organize them into `changelog/v<SemVer>/{en,zh-CN}.md` using the [changelog format](../../../changelog/README.md). The generator concatenates released files unchanged per language into `internal/core/manage/changelog_core.go`; the API reads versions and dates from their headings. After editing released notes, run `go generate ./internal/core/manage` and deliver both source notes and generated content.
