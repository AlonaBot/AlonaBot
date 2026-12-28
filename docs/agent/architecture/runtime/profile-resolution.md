# 配置文件解析

本页说明配置文件（Profile）快照的建立、读取方、平台设置与回复修饰、会话访问以及有效覆盖的下发路径，面向修改 `internal/core/profile` 或其读取方的贡献者。
更新时机：Profile 快照、读取接口、覆盖下发或会话访问的所有者变化时。

管理端点见[配置文件与会话访问](../../../reference/management/conversations/profiles.md)。

## 快照与管理写入

`internal/core/profile` 负责配置文件的存储编排、实例与会话解析、Active schema 覆盖校验及管理方法。`profile.New(ctx, profile.Options{Store, Settings, Schema})` 建立一次操作的快照；管理写入后刷新状态快照，下一次独立操作重新构造。`Resolve(instance, session) Profile` 与 `Overrides(pluginID) map[string]map[string]json.RawMessage` 在内存中读取快照。HTTP 管理调用方串行化写入，并从读取 Active schema 到提交持有相应插件的管理锁。

## 管理服务与固定服务

`internal/api/packages` 通过 `RegisterPackages` 注册管理员包查询与安装服务，安装与 HTTP 入口共用 `component.Installer`。`internal/api/profiles` 注册管理路由，并通过 `RegisterProfiles` 注册四个 `core.profile.*` 固定服务。写入由 `profile/edit` 处理。`alonabot profile` 通过管理 API 操作。

固定服务 list/current 直接读快照，assign 跳过 schema，set 只读取调用插件的 schema；写入沿 catalog → instances → 包锁（仅 set）尝试互斥，占用时立即返回 FAILED_PRECONDITION。

## 读取方

`internal/core/app` 将 `profile.Reader` 传给 Router、工具目录与 runtime，分别读取路由配置、工具策略和 Bootstrap 覆盖。Router 通过 `Options.Profiles` 解析插件开关、消息配置和命令前缀；`Router.Options.MessageConfig` 按会话配置文件读取 Active 配置，并合并 `Resolve` 与有效 `Overrides`。

`profile.WithView` / `ReadView` 使一次准入与消息过滤共用配置文件选择、开关、Active 与有效覆盖。PreEvent 在媒体准备前检查开关。

## 根调用

`router.Invocation.ProfileID` 与 `Root` 随 Handler、Service、Hook、定时任务与延续附件传递；`Begin() func()` 保留和释放根引用，`AfterFinished(func())` 在整条根调用及延续释放后锁外执行，根已结束时立即执行新登记回调，用于 default Pending 的延后 reload。

## 平台设置与命令前缀

`profile.Service.EffectivePlatform(id string) (prefixes []string, reply settings.Reply, err error)` 按键合并当前 default 与覆盖，保留显式零值。`internal/core/app` 向 Router 注入 `Options.Prefixes func(context.Context, *pb.Target) ([]string, error)`，派发使用完整 Target，菜单使用实例身份与 chat 选择聊天的配置文件，话题共用 chat 菜单；同时经 `message.Service.SetReply(resolve func(context.Context, *pb.Target) (settings.Reply, error))` 注入回复读取。

## 回复修饰

请求 `SendRequest.reply_config` 的命令反馈通过 `Invocation.Root` 共享首条修饰资格，单独请求 `forward_config` 的正文保留此资格，根结束时清理。Core 在 Hook 前加入请求所需的修饰并复检。

Edit 修饰按 Caller Session、完整 Target 与选定物理消息 ID 的已确认片段关联；非空修饰由 `message.Service.OpenReplyStore` 存入独立 `runtime/reply.sqlite`，按需读取，Session 清理删除关联，Core 启动清理旧运行文件，关闭时释放连接。组件 Session 退出时，`runtime.detach` 调用 `message.Service.Release(router.Caller)`，配置读取中的准备及迟到回执随之失效。

## 会话访问

会话访问模式和名单由状态库 `profile` 按配置文件保存；准入在一次状态库快照中读指派和访问设置，复用配置文件指派的优先顺序。Router 在事件派发前检查，命令、发信和工具确认复用 Core 策略；全局禁止的现有判断保持不变。

## 覆盖下发

`slots.Controller.NotifyProfileOverrides` 读取新快照并向当前在线 Session 下发有效覆盖全集，失败关闭原 Session 并返回实际错误；离线插件在下次 Bootstrap 接收。`profile.Reader.BootstrapProfiles` 按候选 Schema 筛选覆盖集合，无 Schema 时写入空对象。

`contracts/configschema.Schema.ApplyProfile(raw json.RawMessage, overrides map[string]json.RawMessage) (json.RawMessage, error)` 提供字段路径替换，`sdk/config.Config.WithOverrides(overrides map[string]json.RawMessage) (Config, error)` 建立独立只读视图并保留子路径。SDK 原子发布集合，每次 Context 构造冻结视图，`c.Config()` 返回整个插件的调用配置，`p.Config()` 与 `s.Config()` 保持基础配置。

## SDK 读取有效覆盖

`config.ProfileOverrides(ctx context.Context) (map[string]map[string]json.RawMessage, error)` 从 ctx 所属 Session 的 Plugin 读取当前有效覆盖集合并返回深拷贝，HTTP 与生命周期共用该所有者，同进程多个插件各自隔离；独立进程沿用默认 Session。数据复用 Bootstrap/通知的原子发布，Agent 将其与基础配置、`core.profile.list` 合并计算人格引用。
