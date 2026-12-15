# SDK 具名取值

本页列出 SDK 固定取值字段使用的具名枚举、共享类型与转换规则，面向读写这些字段的组件作者。
更新时机：新增或改变具名枚举及其共享来源时。

## 具名枚举

SDK 固定取值字段使用具名枚举：

- `tool.Info.Policy` 使用 `tool.Policy`（`PolicyAllow`、`PolicyConfirm`）。
- `command.Position.Mode` 使用 `command.Mode`（`ModeAuto`、`ModeManual`）。
- `message.CommandInvokedPayload.Result` 使用 `message.CommandResult`。
- `message.MessageFormat.Sources` 使用 `[]message.MediaSourceName`。
- `packages.Info.Role` 与 `pluginindex.Plugin.Role` 共用 `manifest.Role`。
- Manifest 的迁移与准备期声明使用 `manifest.MigrationMode`、`manifest.PrepareEffects`。
- 配置校正原因使用 `configschema.CorrectionReason`，调试范围与阶段使用 `debugapi.ActionScope`、`debugapi.Phase`。

## 类型转换与例外

动态 string 赋值须显式转换，读取为 string 时使用 `string(value)`；JSON 值保持原样。`tool.Default` 保持原有声明；`llm.Response.StopReason` 保留 string，完整透传 Provider 的其他结束原因。

## 命令菜单

命令菜单的 Scope.Type 使用 `command.MenuScopeType`：`MenuDefault`、`MenuChat`、`MenuAdministrators`、`MenuMember`。default 菜单的写入由 Core 管理。

## 共享枚举与角色常量

共享枚举由 `contracts/manifest.Role`、`contracts/command`（菜单模式与位置）、`contracts/message`（命令结果与媒体来源）维护；SDK 名称保留为类型别名。Core 状态使用同一底层为 string 的类型，持久化与线上值保持原样。钩子 user/assistant 常量从 `llm.Role` 推导，tool 角色由钩子独立声明。
