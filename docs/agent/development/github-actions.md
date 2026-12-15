# GitHub Actions

[Quality gate](../../../.github/workflows/ci.yml)在目标为 main 的 PR 和手动触发时运行；Release 工作流在构建与发布产物前调用同一门禁。推送到 main 不触发此工作流。`Repository checks` 检查空白与 main 的文件范围，纯文档 PR 在此结束。

## 代码检查

`Repository checks` 按 PR 改动的路径决定后续 job。Go 源码、协议、嵌入的官方源清单、构建与 CI 工具改动时，`Code checks` 执行格式、[注释检查](../../../scripts/commentcheck/main.go)、Protobuf 生成一致性、`go vet ./...`、`golangci-lint run`（只报告相对 base 新增的问题）、受影响包的普通测试和 `go build ./...`。普通测试覆盖改动 Go 文件所在的根 module 包；`contracts/` 改动增加协议测试，根 `go.mod`/`go.sum` 改动运行根 module 的全量普通测试，已删除的包跳过。

Core、SDK、协议、`tests/e2e`、`scripts/scenarios/`、`scripts/platform/` 或 `ci.yml` 改动时，`Code checks` 还会构建场景与恢复夹具（`Build scenario fixtures`），同一 PR 另运行 `Platform builds`。

## 端到端测试

Core、SDK、协议等生产代码、`tests/`、示例插件与 `plugintest/` 的改动运行 `End-to-end tests`。用例按 [scripts/integration.py](../../../scripts/integration.py) 分成两个并行的 job：`toolchain` 反复编译组件工程，`runtime` 包含其余全部用例，新增用例缺省归入 `runtime`。组内沿用串行执行与 30 分钟包期限。

## 平台构建

`Platform builds` 对[五个发行目标](../releasing.md#构建参数)执行 `CGO_ENABLED=0 go build ./...`；涉及 Windows 场景源（`scripts/platform/` 的生成器与模板、`scripts/scenarios/`、`tests/e2e/`、`ci.yml`）时，先用 overlay 对 Windows 版 e2e 源执行 `go vet`。

## PR 检查汇总

`PR checks` 汇总 `Repository checks`、`Code checks` 和 `End-to-end tests` 的结果，是分支保护要求的检查；未触发的 job 视为通过。`Platform builds` 不在汇总内，需单独查看结果。

## 手动触发和发布

手动触发和发布在仓库检查后不按路径筛选，并行运行 `Race tests`（含格式、注释、生成一致性与 vet）、带 race 的 `End-to-end tests`、`Platform builds`（含 Windows 场景源检查）与 `Release tools`；发布检查使用对应发行 tag。完整 job 的失败摘要使用英文，并保留各步骤的完整日志。

PR 只运行按路径选出的检查，race 与发行工具证据取自手动或发布运行的完整 job。main 路径检查排除个人维护资料，产品中的技能功能和测试工具照常保留。

## Go 缓存

所有 Go job 按根 `go.sum` 与 `tests/go.sum` 读取同一份依赖和编译缓存。[Go cache](../../../.github/workflows/go-cache.yml) 在推送到 main 时检查这份缓存，缺少时重新编译并保存，已有时直接结束。PR 命中后不再保存自己的副本；改动依赖的 PR 首次运行重新编译。

## PR 元数据与权限

[PR metadata](../../../.github/workflows/pr-metadata.yml)验证非草稿 PR 的说明；triage 和 auto-assign 只处理 GitHub 元数据，不执行 PR 代码。代码检查使用只读权限，不接触生产 secret。分支保护另由维护者配置。
