# GitHub Actions

[Quality gate](../../.github/workflows/ci.yml)在目标为 main 的 PR 和手动触发时运行；Release 工作流并行执行归档构建与同一门禁，全部通过后等待发布审批。推送到 main 不触发此工作流。`Repository checks` 检查空白、main 的文件范围和[文档引用](../../scripts/doccheck/main.go)，纯文档 PR 在此结束。

## PR 代码检查

`Repository checks` 按 PR 改动的路径决定是否运行 `Code checks`。Go 源码、协议、`tests/`、示例、嵌入的官方源清单、构建与 CI 工具改动时，`Code checks` 执行格式、[注释检查](../../scripts/commentcheck/main.go)、Protobuf 生成一致性、`go vet ./...`、`golangci-lint run`（只报告相对 base 新增的问题）、受影响包的普通测试和 `go build ./...`。`tests/` 的端到端用例在 PR 上只做 `go vet`，保证能编译，不运行。

普通测试覆盖改动 Go 文件所在的根 module 包；`contracts/` 改动增加协议测试，根 `go.mod`/`go.sum` 改动运行根 module 的全量普通测试，已删除的包跳过。

`PR checks` 汇总 `Repository checks` 和 `Code checks` 的结果，与 `Repository checks`、`PR description` 一起列入 main 的必需检查；按路径跳过 `Code checks` 时汇总可通过。端到端行为、race 和其他平台的问题不由 PR 检查发现，改动涉及这些范围时按[影响范围](verification.md#按影响范围选择测试)在本地运行，或对 PR 分支手动触发工作流。

## 手动触发和发布

手动触发和发布在仓库检查后并行运行下列 job，发布检查使用对应发行 tag：

- `Race tests`：格式、注释、生成一致性、vet 与全量 race 测试。golangci-lint 只在 PR 上运行。
- `End-to-end tests`：启用 race，用例按 [scripts/integration.py](../../scripts/integration.py) 分成两个并行的 job：`toolchain` 反复编译组件工程，`runtime` 包含其余全部用例，新增用例缺省归入 `runtime`。组内沿用串行执行与 30 分钟包期限。
- `Platform builds`：先用 overlay 对 Windows 版 e2e 源执行 `go vet`，再对[五个发行目标](releasing.md#构建参数)执行 `CGO_ENABLED=0 go build ./...`。
- `Release tools`：测试打包与发行检查工具，编译发行端到端测试，构建场景与恢复夹具。

质量检查与归档构建并行，镜像验证依赖归档。任一环节失败都会阻止进入审批，排障时先核对已有草稿和产物。完整 job 的失败摘要使用英文，并保留各步骤的完整日志。main 路径检查排除个人维护资料，产品中的技能功能和测试工具照常保留。

## Go 缓存

所有 Go job 按根 `go.sum` 与 `tests/go.sum` 读取同一份依赖和编译缓存。[Go cache](../../.github/workflows/go-cache.yml) 在推送到 main 时检查这份缓存，缺少时重新编译并保存，已有时直接结束。PR 命中后不再保存自己的副本；改动依赖的 PR 首次运行重新编译。

## PR 元数据与权限

[PR metadata](../../.github/workflows/pr-metadata.yml)验证非草稿 PR 的标题、正文及新增提交消息；triage 和 auto-assign 只处理 GitHub 元数据，不执行 PR 代码。代码检查使用只读权限，不接触生产 secret。分支保护另由维护者配置。
