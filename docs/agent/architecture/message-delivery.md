# 消息出站路径

本页说明出站格式查询与预检、发送与编辑中的 Hook 校验、AfterSend 观察以及原生资源定义在 SDK、Core 与 Adapter 之间的分工，面向修改消息服务、出站 Hook 或扩展资源的贡献者。
更新时机：出站准入、预检来源、Hook 执行或资源定义的所有者变化时。

接口契约见[按目标查询与预检出站消息](../../reference/message/outbound-messages.md)。

## 格式查询与预检

出站格式查询通过当前目标和 `CheckSend` 准入。`send.GetMessageFormats` 独立调用，Context 方法保留可信父调用。`remote` 从实例所属 REGISTER 和能力快照返回描述，SDK 从冻结注册表公布格式、动作与只读预检，`remote` 通过 operations 目录发现预检并绑定原 Session 与代次。

标准字段 Schema 与消息工具例子归 `sdk/message.StandardFormats`，平台规则归 Adapter 注册表的支持策略与只读检查；Core 使用 pb 类型，SDK 在公共类型与协议之间转换。

## 平台文件复用

`internal/app` 通过 `SetCheckSource` 装配 `media.Store.PrepareSendSource`，以已解析实例对象核对平台文件复用，Store 与发送租约共用来源 Session、期限和完整目标 Grant 授权，预检只读取元数据并保留原来源 token。

## 片段回执与 Hook 改链

`send.Options.KeepSegmentIndexes` 在 SendRequest 显式要求原始片段回执；消息服务跟踪 Core 内建修饰来源，并复用 BeforeSend Runner 的逐 Hook 校验回调，在非等值改链时于按钮、媒体及平台副作用前拒绝。

普通发送与编辑的 Hook 接收完成渲染和回复修饰的文本，Core 在每份 Hook 回包清除外部 Markdown 标记，再从等值或唯一原文恢复归属；最终格式、来源及扩展检查先于按钮签发和媒体租约。

## 工具确认

`sdk/tool.RequireConfirmation` 通过追加的协议字段进入现有确认链，deny 优先；`tool.Authorize` 按操作策略决定是否询问。

## Hook Runner 与 AfterSend

`internal/core/hook.Runner` 拥有 AfterSend 的接纳、批次执行与排空。消息服务在平台操作前通过 `PrepareAfterSend` 固定快照并预留容量，平台完成后异步提交；调用方返回独立于观察执行。批次沿用 Hook 顺序，独享 REQUEST_TIMEOUT；Core 停止时调用 `Close` 排空或取消，归还活动及根调用引用。调优表定义并发和总容量。

三个阶段共用执行起点。入站步骤从配置读取开始，随后记录请求准备、实际组件调用与回包校验。入站 Hook 的配置读取失败保留独立步骤，停用的 Hook 跳过执行。

## 原生资源定义

`contracts/message` 持有共用的原生资源模型、JSON 与 protobuf 转换，SDK 的公开类型保留原名称；`contracts/validate.Definitions` 编译同一 Schema 并按注解交接资源节点。

Core 的 `adapter.DefinitionProvider` 返回实例冻结定义；`trustedEvent`、`Invocation` 与 continuation 随附接收快照，remote 单向依赖 router，router 通过 adapter 层的公共抽象读取定义。媒体对象、令牌与回收仍归 media Store。
