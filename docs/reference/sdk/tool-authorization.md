# 工具授权与托管操作

本页说明托管操作的同步、操作策略查询与执行前授权和用户确认，面向提供或调用工具的插件与 Agent 作者。
更新时机：`tool.SyncOperations`、`tool.OperationPolicies`、`tool.Authorize`、`tool.RequireConfirmation` 的语义变化时。

## 同步托管操作

插件可在 `Plugin.OnActivated` 内用 `tool.SyncOperations(ctx, []tool.OperationSpec{…})` 同步托管操作。运行期目录变化时重新提交完整清单。

同步完成前，尚未登记的操作在没有覆盖时缺省为 ALLOW。用 `tool.DefaultAllow` 或 `tool.DefaultConfirm` 声明 `OperationSpec.DefaultPolicy`，零值允许。读取生效策略时比较 `tool.PolicyConfirm` 或 `tool.PolicyAllow`。

## 按会话策略过滤

常规 Agent 调用进入一轮时，用 `tool.OperationPolicies(ctx)` 获取当前会话的策略，构建模型工具目录时过滤 `tool.PolicyDeny`。执行时用 `tool.Authorize` 核对策略。独立工具通过 `tool.List` 查询，列表已过滤 DENY。

## 授权与确认

| 接口 | 用途 |
| --- | --- |
| `tool.Authorize` | 策略允许时返回 nil，拒绝时报错，要求确认时询问用户 |
| `tool.RequireConfirmation` | 即使策略允许也询问用户，拒绝优先 |

必须确认的操作使用 `tool.RequireConfirmation`，即使目录尚未同步或生效策略为 ALLOW 也要求可信 Actor 和目标。

### 本地文件确认

读取需要用户确认的本地文件前，调用 `tool.RequireConfirmation(ctx, operation, summary, effect)`，完整展示路径与目标。它在策略 allow 时仍运行现有确认流程，deny 优先拒绝；缺少可信交互 Actor 时失败。摘要沿用 1024 字节上限，超长摘要返回错误。`tool.Authorize` 保持按现有策略决定是否确认。

固定服务与协议字段见[工具服务](../protocol/tool-services.md)，管理端的策略覆盖见[工具策略](../management/tool-policies.md)。
