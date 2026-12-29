# GitHub Actions

本页说明每个工作流什么时候运行、检查什么，面向排查 CI 失败或修改工作流的贡献者。
更新时机：工作流的触发条件、job 或必需检查变化时。

| 工作流 | 什么时候运行 | 做什么 |
| --- | --- | --- |
| [Quality gate](../../.github/workflows/ci.yml) | 目标为 main 的 PR、手动触发、发布 | 检查代码 |
| [Release](../../.github/workflows/release.yml) | 推送正式版本 tag，或手动指定 tag | 构建并发布，见[发行维护](releasing.md) |
| [PR metadata](../../.github/workflows/pr-metadata.yml) | 非草稿 PR | 检查标题、正文和新增的提交消息 |
| [Go cache](../../.github/workflows/go-cache.yml) | 推送到 main | 保存依赖与编译缓存 |
| [PR triage](../../.github/workflows/pr-triage.yml)、[Auto assign](../../.github/workflows/auto-assign.yml) | PR 变化 | 添加标签与指派，不执行 PR 中的代码 |

代码检查只有读取权限，不接触生产 secret。main 的必需检查是 `Repository checks`、`PR checks` 和 `PR description`。

## PR 代码检查

`Repository checks` 每次都运行，检查空白、[文档引用](../../scripts/doccheck/main.go)和 main 的文件范围。个人维护资料、凭据和本地测试不能进入 main。只改文档的 PR 到这里结束。

`Code checks` 只在改动涉及 Go 源码、协议、测试、示例、Dockerfile、CI 或构建工具时运行：

- 格式、[注释检查](../../scripts/commentcheck/main.go)和 Protobuf 生成结果是否一致。
- `go vet ./...` 与 `go build ./...`。
- `golangci-lint run`，只报告新增的问题。
- 受影响的包的普通测试。修改 `contracts/` 时增加协议测试，修改根 `go.mod` 或 `go.sum` 时测试整个根 module。
- 端到端用例只编译，不运行。

`PR checks` 汇总前两项。`Code checks` 因路径不符跳过时也算通过。

PR 检查发现不了端到端行为、数据竞争和其他平台的问题。改动涉及这些内容时，按[影响范围](verification.md#按影响范围选择测试)在本地运行，或对分支手动触发 Quality gate。

## 手动触发和发布

手动触发和发布时，`Repository checks` 通过后并行运行：

| Job | 内容 |
| --- | --- |
| `Race tests` | 格式、注释、生成一致性、`go vet` 与全部 race 测试 |
| `End-to-end tests` | 端到端测试，启用 race，分为 `toolchain` 与 `runtime` 两组 |
| `Platform builds` | 构建[五个目标平台](releasing.md#构建参数)，并对 Windows 端到端场景运行 `go vet` |
| `Release tools` | 测试打包与发行检查工具，编译发行端到端测试，构建场景与恢复夹具 |

- `golangci-lint` 只在 PR 上运行。
- 端到端测试的分组规则在 [`scripts/integration.py`](../../scripts/integration.py)。反复编译组件工程的用例归入 `toolchain`，其余都归入 `runtime`，新增用例不会漏掉。
- job 摘要只提示失败，完整输出在失败步骤的日志中。

## Go 缓存

全部 Go job 共用一份缓存，由根 `go.sum` 与 `tests/go.sum` 决定。main 上没有对应的缓存时，`Go cache` 重新编译并保存。

修改依赖的 PR 第一次运行时没有缓存，会慢一些。
