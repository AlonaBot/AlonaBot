# Goal 管理与恢复

本页说明 Goal 的创建、查询、暂停、取消、评估与恢复契约，面向通过 `sdk/agent/goal` 管理目标或提供 Checker 的组件作者。
更新时机：Goal 的请求、状态、评估或恢复策略变化时。

Goal 公共入口放在 `sdk/agent/goal`：

```text
goal.Create(ctx, CreateRequest) (Goal, error)
goal.Get(ctx, id string) (Goal, error)
goal.List(ctx) ([]Goal, error)
goal.Pause(ctx, id string) (Goal, error)
goal.Resume(ctx, id string) (Goal, error)
goal.Cancel(ctx, id string) (Goal, error)
```

## 创建参数与状态

| `CreateRequest` 字段 | 规格 |
|---|---|
| `Condition string` | 必需，描述可验证的完成条件 |
| `Run agent.RunRequest` | 初始执行输入及工具选择 |
| `EvaluatorModel string` | 空值使用当前版本 Run 选定的模型配置，独立发起评估请求 |
| `Checker string` | 可选的确定性验收服务完整目标 |
| `RecoveryPolicy` | 默认 `Manual`；契约预留 `Automatic` |

`Goal` 返回 ID、创建者插件、条件、恢复策略、状态、已执行 Run 数、最新评估、暂停／失败原因，以及创建和更新时间。时间统一使用 `time.Time`，JSON 编码为 RFC3339。

状态为 `Pending`、`Running`、`Paused`、`Completed`、`Failed`、`Cancelled`。

- 默认每次 Run 结束后，由独立模型评估条件和已记录的执行证据。
- 评估结果为 `NotMet`、`Met`、`Impossible`，均包含原因；`NotMet` 的原因作为下一次 Run 的指导。
- 指定 Checker 时，由其结果决定验收。
- 用 `p.AgentHook(goal.Checker, id).Handle(check)` 登记 Checker，可用 `Priority`、`Optional`、`Handle`，固定允许 `@agent` 并启用受控重入。回调接收 Goal 条件与已记录的步骤，返回同一评估结构。需要自定义访问范围、权限或重入时，用 `p.RPC(goal.Checker(id)).Handle(fn)` 登记，并按需显式设置 `.Access(rpc.AccessAllowlist, "@agent")` 和 `.Reentrant()`。
- 运行或评估发生操作错误时暂停并保存原因，等待恢复。
- `Pause` 协作取消当前 Run并保存已确认步骤；`Cancel` 进入终态。
- 管理服务按真实创建者插件归属鉴权；Agent 的交互管理入口使用可信用户权限。

### 请求与评估载荷

Goal 的 IDRequest.ID 为目标 ID；ListRequest 为空对象，ListResponse.Goals 返回创建者全部目标。Goal.RunCount 为 uint64，LatestEvaluation 可缺失；Reason 保存暂停或失败原因。

CheckerInput 包含 GoalID、Condition、Runs（按顺序的已保存 RunResult）；返回 Evaluation{Verdict,Reason}。CreateRequest.RecoveryPolicy 空值采用 Manual；Automatic 仅为已定义策略，Agent 尚未实现时应明确拒绝。

### 鉴权与状态转换

所有管理接口都须按可信创建者鉴权，未知 ID 返回 NotFound。操作错误进入 Paused，Impossible 进入 Failed，Met 进入 Completed，Cancel 进入 Cancelled。

### 持久化与恢复

目标、进度、执行记录和评估记录归 Agent 数据库；调度复用现有动态任务。

默认恢复契约为 `Manual`：重启后，未完成的执行先暂停。`Automatic` 留给 Agent 后续实现，只恢复重启前仍在运行的目标。用户主动暂停的目标等待显式 `Resume`。

恢复从记录继续安排新的 Run；结果未知的副作用工具调用交由后续步骤核实。每个 Run 重新获取位置、温度等注入信息。

### 手动恢复示例

```go
g, err := goal.Create(c, goal.CreateRequest{
    Condition: "The requested report is saved and the checker accepts it",
    Run: agent.RunRequest{Input: llm.Request{
        Messages: []llm.Message{{Role: llm.RoleUser, Text: "Prepare the report"}},
    }},
    RecoveryPolicy: goal.Manual,
})
if err != nil { return err }
g, err = goal.Get(c, g.ID) // 重启后未完成目标处于 Paused。
if err != nil { return err }
_, err = goal.Resume(c, g.ID) // 从已保存记录安排新 Run，重新取得注入。
return err
```
