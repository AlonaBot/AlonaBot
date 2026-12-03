# Configuration changes while running

A component declaring `"reload":"hot"` fields must register `OnConfigChanged` before startup. Preparation checks both together. Handlers read their frozen complete configuration through `c.Config()` and the corresponding base revision through `c.ConfigRevision()`. Plugin-level `p.Config()` and `p.ConfigRevision()` read the current base configuration; previously acquired `Values` retain their contents.

An Adapter can implement `sdk.AdapterConfig` by returning its configuration object from `PluginConfig() *sdk.Plugin`. Register `OnConfigLoad` and `OnConfigChanged` on that object during construction, then read its prepared `Config()` and `ConfigRevision()` from `Adapter.Start`. The SDK loads `plugin_config_schema.json` from the Adapter's own resources and uses the same update protocol. Account settings continue through `adapter.StartRequest.ConfigJSON`.

Prepare replacement resources from `change.New`. `change.Old` and `p.Config()` retain old values while the callback runs. On success, the SDK atomically publishes base values, Profile views, and revision. On error, the component must retain its old resources and runtime state. Components synchronize their own caches, clients, and background work. For example, use `Change` from `sdk/config` to refresh a value held with `sync/atomic`:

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

Restart-required changes leave the old Session's hot callback count unchanged and pass the complete configuration to the new Session. See [component configuration updates](../reference/management/config-updates.md#component-configuration-updates) for application and conflict handling. `examples/plugins/configdb` demonstrates the declaration and callback observation.
