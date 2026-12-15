# 读取入站引用

本页说明读取入站消息引用、合并转发及其中媒体的方式与快照协议，面向处理引用和转发消息的插件作者与 Adapter 作者。
更新时机：引用快照、转发读取或相关协议字段变化时。

`c.GetSegments[message.ReferenceSegment]()` 读取当前消息的引用。每条引用的 `Snapshot.Chain` 保存直接引用的正文与媒体，`Snapshot.Source` 和 `Snapshot.OccurredAt` 保存平台实际提供的作者和时间。Telegram 可在同一会话的回复事件中携带快照。只有平台标识时，由 Adapter 查询引用内容。

## 快照归属与媒体授权

Core 在入站事件、节点查询结果和 PreEvent 回传边界校验快照与当前目标的归属。快照媒体沿用入站对象登记、Session/目标受限令牌和 `media.Open` 读取。SDK 的事件与 PreEvent 往返保留快照；发送引用时只编码原消息句柄并省略快照。引用中的作者信息保持内容来源语义，本轮 Actor 和权限沿用当前调用。

## 读取合并转发

`c.GetSegments[message.ForwardSegment]()` 读取合并转发，展开后的消息在 `Items`。有转发资源 ID 且尚无正文时，按资源 ID 读取整份转发。混合转发保留已有正文的节点，将查到的缺失节点放回原位置。

单节点读取失败时保留该节点的 ID，并返回包含片段和节点位置的错误。平台只返回部分内容时，已取得的 `Items` 或 `Snapshot` 与错误一起返回。

### 筛选片段与读取媒体

使用 `message.Segment` 选择全部片段。在引用的正文中用 `snapshot.Chain.GetSegments[message.ImageSegment]()` 查找图片，这一步筛选已有内容。图片、语音、视频和文件的字节仍通过 `media.Open` 读取。

## 快照协议

入站 `ReferenceSegment.snapshot=3` 为可选 `ForwardItem`，其内联消息链保存原消息内容及平台提供的来源和时间。Core 在入站、节点查询及 PreEvent 回传边界检查快照归属，递归登记与签发其中的媒体；SDK 出站编码省略快照。

扩展资源在入站边界的校验见[原生扩展资源](extension-resources.md#入站资源校验)。
