# 组件写回配置

本页说明组件如何用 `UpdateConfig` 保存自己的配置，面向组件作者。
更新时机：`UpdateConfig` 的写入规则、错误或 `core.config.patch` 契约变化时。

组件激活后，先在命令或 HTTP 入口检查操作者的权限，再调用 `p.UpdateConfig(cfg)`。例如关闭全局自动解析，只声明要修改的字段：

```go
var cfg struct{ AutoParse bool }
if err := p.Config().Bind(&cfg); err != nil {
    return err
}
cfg.AutoParse = false
return p.UpdateConfig(cfg)
```

## 写入哪些字段

- 参数可以是结构体、结构体指针或 JSON 对象映射。结构体的字段名规则与 `Bind` 相同。
- 传入的字段**全部写入**，包括 `false`、`0` 和空字符串。结构体不带版本信息，长时间持有后整份提交，可能覆盖期间的其他修改。
- 用 `p.Config()` 读取基础配置。`c.Config()` 含有当前会话的覆盖，写回会把这些覆盖变成全局配置。
- 对象按字段合并，列表整表替换。

### 列表中的秘密

- 绑定为 `[]config.Template` 时，用 `row.WithString("key", "")` 清除密钥，把返回的行放回列表再保存。来自旧快照或其他插件的行会被拒绝。
- 直接提交 JSON 对象时，省略的密钥按原来的位置和模板名保留。调整顺序时必须传入对应的密钥。

## 返回结果

| 返回值 | 含义 |
| --- | --- |
| `nil` | 已生效并保存 |
| `*config.SyncError`，用 `errors.As` 判断 | 配置已生效，但同步编辑文件失败 |
| `errcode.InvalidArgument` | 字段值无效，或提交了秘密标记 |
| `errcode.FailedPrecondition` | 基线已过期、已有 Pending、组件正在执行管理操作，或改动需要重启 |

写回只支持热更新，涉及 `restart` 字段的改动需要由管理员在配置页保存。

## 回调与生命周期

- `OnConfigLoad` 和 `OnConfigChanged` 在 `UpdateConfig` 返回前执行。调用前先释放回调需要的锁。
- 在回调中再次写回会立即失败。
- 实际变化的路径在 `OnConfigChanged` 的 `change.ChangedPaths` 中。
- 当前 handler 的 `c.Config()` 仍是派发时的配置，读取新的基础配置用 `p.Config()`。
- 写入由插件的 Session 执行，原来的命令或 HTTP 请求取消后仍可能完成。没有收到结果时，先重新读取配置，再决定是否重试。

SDK 记录加载回调的错误和 panic 时，会遮盖新旧配置中的字符串值。组件自己记录日志时也应避免输出配置内容。

## 底层服务

SDK 通过组件的 Session 调用 [core.config.patch](../../../../contracts/proto/alonabot/v1/config.proto)，并附上调用开始时的修订号。Core 核对调用方与修订号，再按[热更新](config-updates.md#热更新还是重启)流程生效并保存。
