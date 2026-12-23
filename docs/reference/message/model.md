# 消息模型

本页说明消息片段的构造与读取、会话 SID、入站引用与合并转发的读取和快照协议，以及扩展格式与扩展事件中原生资源的 Schema 标注、定位、入站校验与出站准备，面向收发消息的插件作者、定义平台扩展的组件作者与 Adapter 作者。
更新时机：片段构造函数、片段读取入口、SID 格式、引用快照与转发读取、资源注解、定位规则或资源门禁变化时。

## 构造消息片段

消息构造函数直接返回具体片段。`message.ImageURL(url)` 可直接设置 `Caption` 等字段。片段仍可直接传给接受 `message.Content` 的发送方法，或放入 `message.Chain`。

图片、视频、语音和文件的 `CaptionEntities` 与正文的 `Entities` 使用相同的 `message.TextEntity`。偏移从各自的 `Caption` 开头算起，偏移和长度都以 UTF-16 码元计。下面的链接只覆盖“详情”，前面的 emoji 占两个码元。

```go
image := message.ImageURL("https://example.org/photo.jpg")
image.Caption = "😀详情"
image.CaptionEntities = []message.TextEntity{
    {Type: message.EntityTextLink, OffsetUTF16: 2, LengthUTF16: 2, URL: "https://example.org/details"},
}
```

正文和说明都可用 `message.EntityBlockquote`（10）标记引用，用 `message.EntityExpandableBlockquote`（11）标记可折叠引用。两者只标记一段文字。引用另一条消息时使用 `message.ReferenceSegment`。

给 `part` 赋不同类型的片段时，声明为 `var part message.Segment = message.Text(text)`。接收 `media.Image`、`media.Video`、`media.File` 的结果时先检查 `err`，出错时片段为对应类型的零值。

文本、富文本与 Markdown 的写法见[文本格式与出站渲染](outbound.md#文本格式与出站渲染)。

## 读取当前消息的片段

读取当前消息时，命令、消息、正则、会话入站 Hook 和延续 Context 支持 `c.GetSegments[message.ImageSegment]()` 等类型筛选。读取引用和转发见[读取入站引用](#入站引用)。

## 会话 SID

会话 SID 使用 `实例:类型:会话ID[#话题]`，消息句柄形如 `main:group:-100123#42/777`。给某个用户发私聊时，用 `message.SID(c.Instance(), message.ChatPrivate, userID, "")` 构造目标。

读取旧存储中的场景字符串时，可用 `message.ChatNameOther`、`message.ChatNamePrivate`、`message.ChatNameGroup`、`message.ChatNameChannel` 匹配场景。判断频道用 `c.ChatType() == message.ChatChannel`。

## 入站引用

`c.GetSegments[message.ReferenceSegment]()` 读取当前消息的引用。每条引用的 `Snapshot.Chain` 保存直接引用的正文与媒体，`Snapshot.Source` 和 `Snapshot.OccurredAt` 保存平台实际提供的作者和时间。Telegram 可在同一会话的回复事件中携带快照。只有平台标识时，由 Adapter 查询引用内容。

### 快照归属与媒体授权

Core 在入站事件、节点查询结果和 PreEvent 回传边界校验快照与当前目标的归属。快照媒体沿用入站对象登记、Session/目标受限令牌和 `media.Open` 读取。SDK 的事件与 PreEvent 往返保留快照；发送引用时只编码原消息句柄并省略快照。引用中的作者信息保持内容来源语义，本轮 Actor 和权限沿用当前调用。

### 读取合并转发

`c.GetSegments[message.ForwardSegment]()` 读取合并转发，展开后的消息在 `Items`。有转发资源 ID 且尚无正文时，按资源 ID 读取整份转发。混合转发保留已有正文的节点，将查到的缺失节点放回原位置。

单节点读取失败时保留该节点的 ID，并返回包含片段和节点位置的错误。平台只返回部分内容时，已取得的 `Items` 或 `Snapshot` 与错误一起返回。

#### 筛选片段与读取媒体

使用 `message.Segment` 选择全部片段。在引用的正文中用 `snapshot.Chain.GetSegments[message.ImageSegment]()` 查找图片，这一步筛选已有内容。图片、语音、视频和文件的字节仍通过 `media.Open` 读取。

### 快照协议

入站 `ReferenceSegment.snapshot` 为可选 `ForwardItem`，其内联消息链保存原消息内容及平台提供的来源和时间。Core 在入站、节点查询及 PreEvent 回传边界检查快照归属，递归登记与签发其中的媒体；SDK 出站编码省略快照。

扩展资源在入站边界的校验见[原生扩展资源](#入站资源校验)。

## 原生扩展资源

扩展格式与扩展事件可直接包含 `message.MediaSource`、`ReferenceSegment`、`ButtonsSegment` 和 `Chain`。扩展本身的定义方式见[平台特有的事件和消息片段](https://alonabot.github.io/docs/develop/adapter-extensions#平台特有的事件和消息片段)。

### Schema 注解

Schema 推导在这些类型的节点写入 `x-alonabot-resource`，例如 `{"type":"media","version":1}`；数组、map 和指针保留原有形状，可空资源的 `null` 原样保留。Core 与 SDK 共用该定义 Schema 的编译、精确数值校验和资源定位。

```go
type MediaCard struct {
    Title string              `json:"title"`
    Image message.MediaSource `json:"image"`
}
var ImageCard = message.ExtensionFormat[MediaCard]("sample.image_card", 1)
var MediaReceived = event.Event[MediaCard]("sample.media_received", 1)
```

插件通过 `ImageCard.Segment(card)` 发送。编码后的载荷使用 `MediaCard` 的原生 JSON 字段，媒体来源沿用 `MediaRef`、`Incoming`、`MIME` 等字段名。

Chain 的 JSON 为带 `type` 和 `value` 的片段数组，例如 `[{"type":"text","value":{"Text":"hello","Format":0,"Entities":null}}]`。`message.StandardFormats()` 继续提供 Agent 工具使用的既有形状和来源选项。

### 资源定位

资源定位沿 `properties`、`items`、`prefixItems`、`additionalProperties` 和指向本地 JSON Pointer 的 `$ref` 到资源节点，节点内部由对应资源模型处理。同一载荷位置的同类资源声明合并后只交接一次，冲突声明在编译期报告具体位置。

注册拒绝同一载荷位置的静态引用环；锚点引用、动态引用和嵌套 Schema ID 的定位限制只作用于资源及通往资源的路径，普通分支继续使用共享解析器认可的引用语法与动态作用域。资源外的 `oneOf`、`anyOf`、`allOf` 在注册边界拒绝；chain 内的片段联合及嵌套扩展由链处理流程解释。定义形状变化须增加版本。

### 入站资源校验

扩展格式、扩展事件、引用快照与节点查询的内部链共用定义 Schema 上的资源注解。Emit 或 EmitBatch 交付并登记平台入站对象后，排队事件在内存中保留接收 Session 的只读定义快照；逐插件 PrepareIncoming 及每次 PreEvent 回传均按该快照重新校验和授权。

Adapter 重载后，重载前排队的事件继续使用当时的定义；媒体读取沿原实例的生命周期与既有 TTL 执行。

PreEvent 可删除、重排或复制数组项，Core 按令牌身份恢复来源，未知令牌或其他 Session 的令牌被拒绝。调试注入同样校验扩展资源，并拒绝登记平台 incoming。

### 发送与编辑前的检查

发送、编辑及 Adapter 的只读组合检查按目标实例的冻结定义处理资源。每次 BeforeSend 返回后及最终副作用前，Core 补齐引用、校验结构和格式/来源策略，授权全部媒体并提供可信 MIME，必要时执行只读组合预检。实际发送与编辑才签发按钮和准备媒体租约；失败或取消释放已取得租约。

Adapter 收到同一原生 JSON 中的已准备来源和按钮 token。公开 Sources 描述调用者可用来源；Core 为本次操作解析出的 `platform_file` 保留其既有授权。


扩展格式由同一份类型化定义登记收发方向。仅接收的格式不出现在发送格式查询中；直接发送它也会被 Core 拒绝。回复引用中保存的原消息快照仍按入站方向校验。仅发送的格式不能通过适配器事件声明为平台入站数据。原生 Codec 不授予媒体或按钮权限，资源校验保持在 Core。
