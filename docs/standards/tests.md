# 测试提交规则

提交的测试是长期的维护成本。只有**核心契约**可以新增提交的测试：协议兼容（字段号、帧格式）、状态库迁移与持久化恢复、权限与安全边界、跨进程会话生命周期（崩溃、取消、重连、休眠唤醒）。这几类一旦失效不会被立刻发现，代价又高。功能行为和其余测试在本地写、本地跑，不提交；不新增 SDK 的 `Example`。

## 提交范围

- **核心契约测试**放在负责该行为的包里，不集中到公共目录；PR 正文写明它守住哪条契约；一个 PR 默认最多新增一个。
- **已有测试**（`tests/e2e`、`embedded`、`plugintest`、示例插件和各包测试）只在对应行为变化时同步修改，失效时删除，不为新功能追加用例。
- **依赖方向**：测试、fixture、overlay、CI 与发行验收均遵循[架构地图](../architecture/dependencies.md#依赖方向)。上层应用的业务测试在各自仓库维护。
- **协议编号检查**只有 `contracts/wirespec_test.go`，用来防止误改协议字段号和枚举值。
- **不提交绑定 SDK API 的测试**：
  - `sdk/` 已有的 `example_test.go` 只在对应 API 变化时同步修改或删除，用法写在文档注释里，见 [SDK 注释](comments.md#sdk-注释)。
  - `sdk/` 不新增 `Example` 以外的提交测试。
  - `internal/core/supervisor/` 只保留 `supervisor_test.go`，其中不依赖 SDK API。
  - 不新增 `testdata` 测试插件。这些验证写在 `*_local_test.go`，结果写进 PR。

## 本地验证

- **取舍**：根据规格要求、实际行为风险和已有有效证据判断需要哪些本地测试，按[开发指南](../development/verification.md#验证改动)记录实际输入、命令、平台与结果。
- 核心契约以外的单元测试、边界穷举、回归复现、启动完整 Core 的测试和其他临时测试，写在包目录下以 `_local_test.go` 结尾的文件里。这类文件已被 `.gitignore` 忽略，写多少都可以，不会被提交。不在 Go 包内的一次性脚本放在 `tmp/test/`。

## 前端测试

CI 不跑前端，提交的前端测试没有门禁。

- 纯函数的测试（Schema 解析、patch 构造、API 客户端的请求格式）写在以 `.local.test.ts` 或 `.local.test.tsx` 结尾的文件里，它们已被 `.gitignore` 忽略，vitest 的默认匹配也能运行它们。
- `npm run test` 使用 `vitest run --passWithNoTests`，没有本地测试的检出也能通过。

## 测试取舍与结果

- 不为 getter、构造函数或显而易见的分支写测试；不为了测试导出私有符号，也不为测试建注入框架。
- PR 正文写明本地跑了哪些测试和结果；本地测试不提交，但结论要能复述。
