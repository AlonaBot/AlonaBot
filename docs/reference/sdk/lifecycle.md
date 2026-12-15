# 生命周期回调

本页说明 SDK 生命周期回调在激活、休眠与停止时的执行时机、期限和错误行为，面向编写插件、Agent 与 Adapter 的组件作者。
更新时机：`OnActivated`、`OnSleep`、`OnStop` 等回调的顺序或期限变化时。

Session 的激活阶段与阶段预算见[Session 与调用](../protocol/session.md)。

## 协议就绪回调

SDK 写完 ACTIVATED 并打开本地业务门禁后异步执行 `OnActivated`，组件可在其 context 内调用 SDK 固定服务。停止或断链时 SDK 取消该 context，等到回调返回或原停止截止后执行停止回调。

## 休眠回调

```go
func (p *Plugin) OnSleep(fn func(context.Context) error)
```

- 每个插件最多登记一次。
- SDK 收到原因是 `IDLE` 的 `STOPPING` 时先调用 `OnSleep`，再在剩余预算内调用 `OnStop`；两者共用原停止期限，无新增超时。其他停止原因只调用 `OnStop`。
- 回调返回错误或 panic 时，SDK 将完整错误和 panic 原因写入日志，继续剩余关闭流程。
- 回调到期仍未返回时，SDK 停止等待并继续关闭 Session。
- 唤醒时由 `OnStart` 和 `OnReady` 重新初始化，协议就绪后再次执行 `OnActivated`。

Core 侧的休眠准入与唤醒见[插件休眠](../management/hibernation.md)。
