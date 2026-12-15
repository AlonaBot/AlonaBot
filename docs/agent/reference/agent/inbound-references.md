# 读取入站引用

`c.GetSegments[message.ReferenceSegment]()` 读取当前消息的引用。每条引用的 `Snapshot.Chain` 保存直接引用的正文与媒体，`Snapshot.Source` 和 `Snapshot.OccurredAt` 保存平台实际提供的作者和时间。Telegram 可在同一会话的回复事件中携带快照。只有平台标识时，由 Adapter 查询引用内容。

## 快照归属与媒体授权

Core 在入站事件、节点查询结果和 PreEvent 回传边界校验快照与当前目标的归属。快照媒体沿用入站对象登记、Session/目标受限令牌和 `media.Open` 读取。SDK 的事件与 PreEvent 往返保留快照；发送引用时只编码原消息句柄并省略快照。引用中的作者信息保持内容来源语义，本轮 Actor 和权限沿用当前调用。

## 读取合并转发

`c.GetSegments[message.ForwardSegment]()` 读取合并转发，展开后的消息在 `Items`。有转发资源 ID 且尚无正文时，按资源 ID 读取整份转发。混合转发保留已有正文的节点，将查到的缺失节点放回原位置。

单节点读取失败时保留该节点的 ID，并返回包含片段和节点位置的错误。平台只返回部分内容时，已取得的 `Items` 或 `Snapshot` 与错误一起返回。

### 筛选片段与读取媒体

使用 `message.Segment` 选择全部片段。在引用的正文中用 `snapshot.Chain.GetSegments[message.ImageSegment]()` 查找图片，这一步筛选已有内容。图片、语音、视频和文件的字节仍通过 `media.Open` 读取。

## 扩展资源校验

扩展格式、扩展事件、引用快照与节点查询的内部链共用定义 Schema 上的资源注解。Deliver 登记平台入站对象后，排队事件在内存中保留接收 Session 的只读定义快照；逐插件 PrepareIncoming 及每次 PreEvent 回传均按该快照重新校验和授权。

Adapter 重载后，旧事件继续使用旧定义；媒体读取沿原实例的生命周期与既有 TTL 执行。

PreEvent 可删除、重排或复制数组项，Core 按令牌身份恢复来源，未知令牌或其他 Session 的令牌被拒绝。调试注入同样校验扩展资源，并拒绝登记平台 incoming。
