# GitHub Actions

[Quality gate](../../../.github/workflows/ci.yml)在目标为 main 的 PR 和手动触发时运行；Release 工作流在构建与发布产物前调用同一门禁。推送到 main 不触发此工作流。`Repository checks` 检查空白与 main 的文件范围，纯文档 PR 在此结束。

## 代码检查

Go 或 CI 改动的 `Code checks` 执行格式、生成一致性、vet 和根 module 构建。普通测试覆盖改动 Go 文件所在的根 module 包；`contracts/` 改动增加协议测试，根 `go.mod`/`go.sum` 改动运行根 module 的全量普通测试，已删除的包跳过。

## 端到端测试

Core、SDK、协议等生产代码和 `tests/` 的改动运行 `End-to-end tests`。用例按 [scripts/integration.py](../../../scripts/integration.py) 分成两个并行的 job：`toolchain` 反复编译组件工程，`runtime` 包含其余全部用例，新增用例缺省归入 `runtime`。组内沿用串行执行与 30 分钟包期限。

## PR 检查汇总

`PR checks` 汇总 `Repository checks`、`Code checks` 和 `End-to-end tests` 的结果，是分支保护要求的检查；未触发的 job 视为通过。

## 手动触发和发布

手动触发和发布在仓库检查后并行运行 `Race tests`、带 race 的 `End-to-end tests`、`Platform builds` 与 `Release tools`；发布检查使用对应发行 tag。完整 job 的失败摘要使用英文，并保留各步骤的完整日志。

PR 成功记录轻量检查，race、整合与平台构建证据分别取自对应完整 job。main 路径检查排除个人维护资料，产品中的技能功能和测试工具照常保留。

## Go 缓存

所有 Go job 按根 `go.sum` 与 `tests/go.sum` 读取同一份依赖和编译缓存。[Go cache](../../../.github/workflows/go-cache.yml) 在推送到 main 时检查这份缓存，缺少时重新编译并保存，已有时直接结束。PR 命中后不再保存自己的副本；改动依赖的 PR 首次运行重新编译。

## PR 元数据与权限

[PR metadata](../../../.github/workflows/pr-metadata.yml)验证非草稿 PR 的说明；triage 和 auto-assign 只处理 GitHub 元数据，不执行 PR 代码。代码检查使用只读权限，不接触生产 secret。分支保护另由维护者配置。
