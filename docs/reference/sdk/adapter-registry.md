# 注册 Adapter 实现

本页说明 Adapter 的 `Registry[I]`、Sender 与可选接口、声明冻结与注册错误及入站事件构造，面向实现平台接入的 Adapter 作者。
更新时机：Adapter 注册表、Sender 接口、冻结规则或标准事件构造器变化时。

`Adapter[I].Registry()` 返回 `Registry[I]`，`Start` 返回该实例类型。实例可实现标准 Sender；`ChainSender` 接管整链。

## 格式支持与组合判定

Markdown 通过 `Support(message.StandardMarkdown.Key(), policy)` 显式启用并依赖 `TextSender`；引用和按钮还要求 `ChainSender`。`Support` 只接受版本 1 的标准格式键，未知名称或版本在冻结时报告。

组合说明与只读判定分别使用 `WithCombinations` 和 `WithCheck`。托管 HTTP 路由见[独立 Bot 与 Adapter HTTP](adapter-http.md)。

## 接口与命令能力

`I` 可为接口，冻结采用其静态方法集。`CommandSynchronizer` 与 `CommandMenuController` 共用 `commands.sync` 能力名称；操作目录、菜单配置及直接 RPC 分别按对应接口的冻结资格准入。

`adapter.PlatformFileReader` 是读取平台文件的可选 Adapter 接口；读取平台历史的 `HistoryReader` 见[消息归档与平台补拉](../message/history.md#平台补拉能力)。

## 声明冻结与注册错误

每个 Session 在运行锁和业务准备前冻结一份声明与分发表，并通过 `Descriptor.Validate()` 汇总错误。注册、操作发现和分发共用此快照；生产账号的额外动态方法保持冻结能力不变。共享扩展通过 `adapter.Handle` 登记并绑定 Sender。

声明失败时仅完成认证握手，随后通过现有 `SESSION_ERROR` 报告 REGISTER 阶段及类型化错误码；重复事件按名称判重，重复扩展和动作按名称及版本判重，分类保留为 `ALREADY_EXISTS`。

Adapter 本地保留完整聚合原因，Core 接收安全消息 `invalid adapter descriptor`；该路径先于运行锁、配置准备、HTTP 监听、配置快照及 PREPARED 结束。扩展、事件和动作的载荷 Schema 在资源节点之外禁止使用 `oneOf`、`anyOf` 和 `allOf`。

## 入站事件

Adapter 可用 `adapter.MessageCreated`、`MessageEdited`、`MessageDeleted`、`MemberJoined`、`MemberLeft`、`ReactionAdded`、`ButtonClicked` 从基础事件和标准载荷构造事件；基础事件提供来源、会话及关联消息等字段。

## 发送回执

`ChainSender` 填写片段下标及 `adapter.NewReceipt` 汇总物理回执的规则见[发送回执与片段关联](../message/send-receipts.md)。
