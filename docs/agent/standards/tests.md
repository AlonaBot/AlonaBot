# 测试提交规则

提交的测试是长期维护成本，却只能证明写下它那一刻的行为。改动的验证以**临时的对抗测试**为主：针对本次改动的风险构造输入、并发和失败路径，在本地跑完，把结论写进 PR。仓库默认不新增提交的测试。

- **临时对抗测试**：单元测试、边界穷举、回归复现、需要启动完整 Core 的装配测试，都写在包目录下以 `_local_test.go` 结尾的文件里。这类文件已被 `.gitignore` 忽略，写多少都可以，不会被提交。不在 Go 包内的一次性脚本放在 `tmp/test/`。按[开发指南](../development/verification.md#验证改动)记录实际输入、命令、平台与结果。
- **协议编号检查**只有 `contracts/wirespec_test.go`，用来防止误改协议字段号和枚举值，改协议时同步维护。
- **SDK 用法**写在导出声明的文档注释里，写法见 [SDK 注释](comments.md#sdk-注释)。不新增 `Example` 函数；`sdk/` 下已有的 `example_test.go` 只在对应 API 变化时同步修改或删除。
- **已有的提交测试**（`tests/e2e`、`embedded`、`plugintest`、示例插件和各包测试）只在对应行为变化时同步修改；行为删除或测试已不再证明有效行为时直接删除。不为新功能往这些位置追加用例。
- **新增提交测试**须先取得维护者同意，并在 PR 正文写明它守住的是哪种只有长期运行才会暴露的失败。
- **依赖方向**：测试、fixture、overlay、CI 与发行验收均遵循[架构地图](../architecture/dependencies.md#依赖方向)。上层应用的业务测试在各自仓库维护。
- **不提交绑定 SDK API 的测试**：`internal/core/supervisor/` 只保留 `supervisor_test.go`，其中不依赖 SDK API；不新增 `testdata` 测试插件。
- **前端**：CI 不跑前端，提交的前端测试没有门禁。纯函数的测试（Schema 解析、patch 构造、API 客户端的请求格式）写在以 `.local.test.ts` 或 `.local.test.tsx` 结尾的文件里，它们已被 `.gitignore` 忽略，vitest 的默认匹配也能运行它们。`npm run test` 使用 `vitest run --passWithNoTests`，没有本地测试的检出也能通过。
- 不为 getter、构造函数或显而易见的分支写测试，包括本地测试。
- PR 正文写明本地跑了哪些对抗测试、覆盖了哪些输入和失败路径、结果如何；本地测试不提交，但结论要能复述。
