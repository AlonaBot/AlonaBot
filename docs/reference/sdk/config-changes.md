# 运行中的配置变更

本页说明组件接收热更新配置的 `OnConfigChanged` 契约、Adapter 配置对象及发布与失败语义，面向支持热重载配置的组件作者。
更新时机：`OnConfigChanged`、`config.Change` 或热更新发布规则变化时。

字段声明 `"reload":"hot"` 后，组件须在启动前登记 `OnConfigChanged`；配置声明与回调在准备阶段一起检查。处理器用 `c.Config()` 读取本次调用冻结的完整配置。插件用 `p.Config()` 读取当前基础配置；先前取得的 `Values` 保留原值。

## Adapter 配置

Adapter 可实现 `sdk.AdapterConfig`，通过 `PluginConfig() *sdk.Plugin` 返回持有的配置对象。构造期在该对象上登记 `OnConfigLoad` 与 `OnConfigChanged`，`Adapter.Start` 直接读取已准备的 `Config()`。

SDK 从 Adapter 自身资源读取 `plugin_config_schema.json`，复用相同更新协议；账号配置继续通过 `adapter.StartRequest.ConfigJSON` 提供。

## 读取配置与修订

使用 `Config()` 读取值，在 `OnConfigChanged` 中通过 `change.Old`、`change.New` 更新派生状态。热更新回调仍可用 `change.PreviousRevision` 与 `change.Revision` 关联本次变更。管理客户端通过配置 API 的 `active_revision` 检查并发编辑。

## 热更新的发布与失败

回调通过 `change.New` 准备新资源，`change.Old` 与回调执行期间的 `p.Config()` 保留旧值。成功返回后 SDK 原子发布基础值、Profile 视图和修订；报错时组件须保留旧资源及运行态。缓存、客户端与后台工作的同步由组件负责，热更新沿用组件自己的并发措施。

使用 `sdk/config` 的 `Change`，例如刷新一个由 `sync/atomic` 管理的派生值：

```go
var greeting atomic.Pointer[string]
p.OnStart(func(context.Context) error {
    value := p.Config().String("greeting")
    greeting.Store(&value)
    return nil
})
p.OnConfigChanged(func(ctx context.Context, change config.Change) error {
    value := change.New.String("greeting")
    greeting.Store(&value)
    return nil
})
```

## 重启字段

重启字段变化时，旧 Session 的热更新回调次数保持不变，全部配置交给新 Session。配置应用及冲突条件见[组件配置更新](../management/config-updates.md#组件配置更新)；`examples/plugins/configdb` 提供字段声明和回调观察示例。
