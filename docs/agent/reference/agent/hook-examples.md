# 注入、跨块改写和手动恢复示例

## 按插件和作用域注入

插件 A 在 BeforeRun 中返回 `{Op: Upsert, Key: "location", Scope: Run, Text: "location: Singapore"}`；插件 B 返回 `{Op: Upsert, Key: "temperature", Scope: Run, Text: "temperature: 28 C"}`。

两个插件各自保留所有权，Agent 将两段内容按钩子顺序纳入有效 Injections 列表。A 再次 Upsert 同键会更新位置；B 返回 `{Op: Delete, Key: "temperature", Scope: Run}` 明确删除温度。

A 在 BeforeRequest 中为 location 返回 Request 注入只覆盖本请求，请求结束恢复 A 的 Run 位置。BeforeRun 返回的 Request 注入只用于第一次请求。

## 跨块改写

跨 chunk 改写可将 `"sec"` 暂存在 StreamPatch.State，在下一块 `"ret"` 到来时输出 `"[redacted]"`。每次 Delta 合并私有缓冲和当前文本，输出已可确定的前缀，把剩余内容编码回 State。

End 必须输出余下缓冲并将 State 设为 nil。上游 End 输出先经过下游 Delta，再对下游执行 End；Abort 清理状态且无需补发文本。每个钩子服务与 RequestID 分别保存 State。

## 手动恢复 Goal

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

## 取消后的流式结果

调用取消使最终响应来不及时，GenerateStream 保留成功回调的文本，RunStream 保留成功事件的 RunID、模型文本及 ToolFinished 记录；尚未取得的模型身份和用量留空。成功终态的汇总文本须与已交付文本一致。
