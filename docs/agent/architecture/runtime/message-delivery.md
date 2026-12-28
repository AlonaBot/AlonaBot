# 消息出站路径

本页说明出站格式查询与预检、发送与编辑中的 Hook 校验、AfterSend 观察、原生资源定义以及 Adapter 标准操作在 SDK、Core 与 Adapter 之间的分工，面向修改消息服务、出站 Hook、扩展资源、Adapter 操作或调试调用的贡献者。
更新时机：出站准入、预检来源、Hook 执行或资源定义的所有者变化时；标准操作契约、资格冻结方式或操作目录查询路径变化时。

接口契约见[按目标查询与预检出站消息](../../../reference/message/outbound.md)。

## 格式查询与预检

出站格式查询通过当前目标和 `CheckSend` 准入。`send.MessageFormats` 独立调用，Context 方法保留可信父调用。`remote` 从实例所属 REGISTER 和能力快照返回描述，SDK 从冻结注册表公布格式、动作与只读预检，`remote` 通过 operations 目录发现预检并绑定原 Session 与代次。

标准字段 Schema 与消息工具例子归 `sdk/message.StandardFormats`，平台规则归 Adapter 注册表的支持策略与只读检查；Core 使用 pb 类型，SDK 在公共类型与协议之间转换。

## 平台文件复用

`internal/core/app` 通过 `SetCheckSource` 装配 `media.Store.PrepareSendSource`，以已解析实例对象核对平台文件复用，Store 与发送租约共用来源 Session、期限和完整目标 Grant 授权，预检只读取元数据并保留原来源 token。

## 片段回执与 Hook 改链

`send.Options.KeepSegmentIndexes` 在 SendRequest 显式要求原始片段回执；消息服务跟踪 Core 内建修饰来源，并复用 BeforeSend Runner 的逐 Hook 校验回调，在非等值改链时于按钮、媒体及平台副作用前拒绝。

普通发送与编辑的 Hook 接收完成渲染和回复修饰的文本，Core 在每份 Hook 回包清除外部 Markdown 标记，再从等值或唯一原文恢复归属；最终格式、来源及扩展检查先于按钮签发和媒体租约。

## 工具确认

`sdk/tool.RequireConfirmation` 通过追加的协议字段进入现有确认链，deny 优先；`tool.Authorize` 按操作策略决定是否询问。

## Hook Runner 与 AfterSend

Router 在检查权限和执行 PreEvent 前，按[会话与用户](../../concepts/events-routing.md#一条消息的处理顺序)选择最早可运行的事件。同键后继留在原位，占用队列条数、字节和全局预算。前一条分发链结束后，紧随其后的同键事件才开始计算自己的 `REQUEST_TIMEOUT`。`Continue` 的延续独立运行，不影响下一条分发。

Adapter 的 `Emit` 在入队后即返回，RPC 截止时间只约束接纳。Router 从接纳时开始计时，等待同键前驱时按上面的规则重新起算，等待空闲运行槽仍消耗期限。直接调用 `Router.Deliver` 时，调用方传入的截止时间始终有效。

`internal/core/hook.Runner` 拥有 AfterSend 的接纳、批次执行与排空。消息服务在平台操作前通过 `PrepareAfterSend` 固定快照并预留容量，平台完成后异步提交；调用方返回独立于观察执行。批次沿用 Hook 顺序，独享 REQUEST_TIMEOUT；Core 停止时调用 `Close` 排空或取消，归还活动及根调用引用。调优表定义并发和总容量。

三个阶段共用执行起点。入站步骤从配置读取开始，随后记录请求准备、实际组件调用与回包校验。入站 Hook 的配置读取失败保留独立步骤，停用的 Hook 跳过执行。

## 原生资源定义

`contracts/message` 持有共用的原生资源模型、JSON 与 protobuf 转换，SDK 的公开类型保留原名称；`contracts/validate.Definitions` 编译同一 Schema 并按注解交接资源节点。

Core 的 `adapter.DefinitionProvider` 返回实例冻结定义；`trustedEvent`、`Invocation` 与 continuation 随附接收快照，remote 单向依赖 router，router 通过 adapter 层的公共抽象读取定义。媒体对象、令牌与回收仍归 media Store。

## Adapter 操作目录

`contracts/adapterops` 维护标准操作、RPC 名称及从 protobuf 类型生成的 Schema，`contracts/debugapi` 维护管理调用的 JSON 契约；两者供 Core 与 SDK 共用。SDK 按注册表静态实例类型冻结接口能力和具体标准操作资格，命令同步与作用域菜单分别登记，目录、菜单配置和直接 RPC 共用这份资格；`adapter.operations` 通过原 Session 返回目录，remote wrapper 每次查询并复核实例代次。`sdk/debug` 只连接管理 HTTP API；Core 经既有消息服务和 Router 菜单 worker 执行，经上下文传递 trace 与实例绑定。`sdk/debug` 的释放保持 Core 运行。
