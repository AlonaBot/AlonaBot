# 读取入站引用

`message.ReferenceSegment.Snapshot` 可选地提供原消息的 `*message.ForwardItem`：`Chain` 保存正文与媒体，`Source` 和 `OccurredAt` 保存平台实际提供的作者与时间。Telegram 在同一聊天、同一话题的回复事件中携带快照；缺少快照的平台可通过当前 Context 的 `ReadNodes` 查询原消息，具体支持由 Adapter 提供。

Core 在入站事件、节点查询结果和 PreEvent 回传边界校验快照与当前目标的归属。快照媒体沿用入站对象登记、Session/目标受限令牌和 `media.Open` 读取。SDK 的事件与 PreEvent 往返保留快照；发送引用时只编码原消息句柄并省略快照。引用中的作者信息保持内容来源语义，本轮 Actor 和权限沿用当前调用。

`ReadNodes` 可同时返回有效节点和错误。先处理有效内容，再报告具体缺失项。官方 Agent 的 `/ask` 从参数取问题、从原事件取引用；自由对话共用引用展开。引用读取的部分失败保留问题、有效内容及带路径的缺失说明，图片沿用视觉输入和图片转述流程。
