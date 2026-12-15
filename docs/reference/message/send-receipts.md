# 发送回执与片段关联

本页说明逻辑发送的物理回执、原始片段下标的关联规则及 Adapter 构造回执的方式，面向需要逐片段结果的插件作者与实现 Sender 的 Adapter 作者。
更新时机：回执结构、片段下标规则或汇总规则变化时。

## 保留原始片段下标

需要将物理回执关联回原始 parts 时，交互发送用 `c.Send(content, send.Options{KeepSegmentIndexes: true, ReplyConfig: true})` 保留回复配置，定时发送用 `send.Send(ctx, sid, content, send.Options{KeepSegmentIndexes: true})`。

启用 `KeepSegmentIndexes` 后，Core 为交互与无父调用的包级发送都跟踪原始片段下标。Core 自动添加的引用、提及和独立前缀没有调用方来源；修改已有文本保留其来源，按阈值封装的 forward 关联全部被封装的原始片段。每项物理结果、状态和错误完整保留。AfterSend、调试观察与回复修饰记账继续接收实际发送链及其内部平台下标。

`SendRequest.keep_segment_indexes=3` 由 `send.Options.KeepSegmentIndexes` 设置。

### BeforeSend 改链限制

Core 对每个 BeforeSend 回传先执行既有的无副作用归一化与校验，再立即比较消息链。

等值回传与无 Hook 路径保留原下标映射；首次非等值改链（包括仅改 caption）返回 FAILED_PRECONDITION：`rich receipt attribution unavailable after BeforeSend rewrite`，在按钮签发、媒体租约和平台投递前终止，并返回 REJECTED 回执。

多个 Hook 中首个改链即拒绝，后续恢复原内容的 Hook 不再执行。普通 Send、SendTo、SendText 和 Stream 保持现有调用前提和 Hook 改链行为；需要原始 parts 回执的富消息发送须显式传入此选项。

## 整链发送与片段下标

`ChainSender` 自行填写 `SendResult.PartResults`，`SegmentIndexes` 指向本次收到的链的零基顶层下标；一项物理操作消费整链时列出全部下标，拆分发送按实际操作分组。Core 用主消息 ID 对应的 accepted 部件确认哪些回复前缀与提及已投递，再为后续 Edit 恢复修饰。

严格原片段回执也只重映射 Adapter 已提供的下标。只返回顶层 ID 或省略相关片段明细时，整体回执仍保留，相应回复编辑修饰与原片段关联缺失。独立 Sender 的顶层片段映射由 SDK 分发补齐。

## 逻辑发送与物理回执

一次逻辑发送使用 `adapter.NewReceipt(to)`。每次物理操作执行后 `Add(part)` 自动分配连续的 PartIndex，并复制 SegmentIndexes 和 PlatformMessageIDs 作为记录时的快照；调用方可复用输入缓冲，Error 对象、ID 不可用标记及其他字段保留原有语义。

若失败导致执行中止，以剩余操作的片段下标分组调用 `MarkNotAttempted(groups...)`。

## 回执汇总

`Result(acceptedAt, capabilitiesUsed)` 保留全部操作回执：全部接受为 accepted，部分接受为 partial，无接受且存在未知为 unknown，其余为 rejected。

逻辑发送结果按首次出现顺序去重已接受消息 ID，以第一个为主 ID；对同一消息的 markup 更新仍保留独立物理回执，相册 ID 顺序保持不变，并同时返回首个操作错误。

独立 Sender 返回 partial 和已确认 ID、缺少物理明细时，以 unknown 部件保留这些 ID、原错及片段归属；逻辑结果保留 Sender 的主 ID，后续片段为 not_attempted。每次物理发送前检查取消或到期，已取得的回执完整保留。
