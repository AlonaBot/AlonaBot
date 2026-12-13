# 测试提交规则

提交的测试是长期的维护成本。仓库不再新增提交的测试（包括集成测试和 SDK 的 `Example`），只维护**协议编号检查**和已有测试；其余测试在本地写、本地跑，不提交。

- **已有测试**（`tests/e2e`、`embedded`、`plugintest`、示例插件和各包测试）只在对应行为变化时同步修改，失效时删除，不为新功能追加用例。
- **依赖方向**：测试、fixture、overlay、CI 与发行验收均遵循[架构地图](../architecture/dependencies.md#依赖方向)。上层应用的业务测试在各自仓库维护。
- **协议编号检查**只有 `contracts/wirespec_test.go`，用来防止误改协议字段号和枚举值。
- **不提交绑定 SDK API 的测试**：`sdk/` 已有的 `example_test.go` 只在对应 API 变化时同步修改或删除，用法写在文档注释里，见 [SDK 注释](comments.md#sdk-注释)；`internal/core/supervisor/` 只保留 `supervisor_test.go`，其中不依赖 SDK API；不新增 `testdata` 测试插件。这些验证写在 `*_local_test.go`，结果写进 PR。
- **取舍**：根据规格要求、实际行为风险和已有有效证据判断需要哪些本地测试，按[开发指南](../development/verification.md#验证改动)记录实际输入、命令、平台与结果。
- 单元测试、边界穷举、回归复现、启动完整 Core 的测试和其他临时测试，写在包目录下以 `_local_test.go` 结尾的文件里。这类文件已被 `.gitignore` 忽略，写多少都可以，不会被提交。不在 Go 包内的一次性脚本放在 `tmp/test/`。
- **前端**：CI 不跑前端，提交的前端测试没有门禁。纯函数的测试（Schema 解析、patch 构造、API 客户端的请求格式）写在以 `.local.test.ts` 或 `.local.test.tsx` 结尾的文件里，它们已被 `.gitignore` 忽略，vitest 的默认匹配也能运行它们。`npm run test` 使用 `vitest run --passWithNoTests`，没有本地测试的检出也能通过。
- 不为 getter、构造函数或显而易见的分支写测试。
- PR 正文写明本地跑了哪些测试和结果；本地测试不提交，但结论要能复述。
