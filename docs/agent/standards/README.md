# AlonaBot 编码规范

本目录是 Core、SDK、协议与示例代码的编码和测试提交规则，PR 审查按本目录检查。贡献流程见[贡献指南](../../../CONTRIBUTING.zh-CN.md)，模块边界见[架构地图](../architecture/README.md)。
更新时机：新增、改名或删除本目录的页面时。

## 本目录

| 页面 | 内容 |
| --- | --- |
| [`go-style.md`](go-style.md) | Google Go 风格基线与新增、修改文件的适用范围 |
| [`naming.md`](naming.md) | 领域术语、命名规则与命名常量 |
| [`code-structure.md`](code-structure.md) | 按职责分文件、SQL 文件存放与接口设计 |
| [`business-boundaries.md`](business-boundaries.md) | 业务函数不掺入追踪等附加功能 |
| [`validation.md`](validation.md) | 只在信任边界校验，不做防御性编程 |
| [`resource-lifecycle.md`](resource-lifecycle.md) | context 传递与 goroutine、连接、锁和临时文件的所有权 |
| [`error-handling.md`](error-handling.md) | 错误链、部分成功与限额、重试的依据 |
| [`comments.md`](comments.md) | 包文档、文档注释、SDK 英文注释与用法代码、step 注释与空行 |
| [`logging-output.md`](logging-output.md) | slog 默认 Logger 与英文程序输出 |
| [`state-store.md`](state-store.md) | Core 状态库经 GORM 读写，DDL 用 go:embed 读入 |
| [`compatibility.md`](compatibility.md) | 状态库迁移与公开接口的版本规则 |
| [`protocol-evolution.md`](protocol-evolution.md) | 协议版本与改 `.proto` 的字段号纪律 |
| [`tests.md`](tests.md) | 只为核心契约提交测试，功能行为用本地测试 |
