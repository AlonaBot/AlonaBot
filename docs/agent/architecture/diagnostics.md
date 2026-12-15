# 诊断包采集

本页说明诊断包的收集、脱敏与写入由哪些模块负责，以及在线与停机两种数据来源，面向修改诊断导出的贡献者。
更新时机：诊断数据来源、共用入口或脱敏所有者变化时。

命令与端点见[诊断包](../../reference/management/observability/diagnostics.md)。

`internal/core/diagnostics` 负责诊断数据收集、脱敏与 zip 写入。`internal/core/manage` 的诊断端点与 `cmd/alonabot` 的 `diagnose` 共用 `Write(ctx context.Context, w io.Writer, src Source, opts Options) error`。`Running` 复用当前 `state/component.Store` 与 Schema 回调；`Directory` 对已有 `core.lock` 的只读句柄用 `x/sys` 取得与 Core 相同的 flock / LockFileEx 独占锁，用现有 GORM/SQLite 只读查询主库及已有 WAL 的临时副本。诊断包复用 `state/component` 的记录类型、`contracts/configschema` 的迁移与秘密路径及 `internal/core/secret` 的引用格式；认证、HTTP 响应与 CLI 输出替换由各入口负责。
