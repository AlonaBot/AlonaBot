# 消息片段与会话 SID

本页说明消息片段的构造与读取方式，以及会话 SID 的格式，面向收发消息的插件作者。
更新时机：片段构造函数、片段读取入口或 SID 格式变化时。

## 构造消息片段

消息构造函数直接返回具体片段。`message.ImageURL(url)` 可直接设置 `Caption` 等字段。片段仍可直接传给接受 `message.Content` 的发送方法，或放入 `message.Chain`。

给 `part` 赋不同类型的片段时，声明为 `var part message.Segment = message.Text(text)`。接收 `media.Image`、`media.Video`、`media.File` 的结果时先检查 `err`，出错时片段为对应类型的零值。

文本、富文本与 Markdown 的写法见[文本格式与出站渲染](formatting.md)。

## 读取当前消息的片段

读取当前消息时，命令、消息、正则、会话入站 Hook 和延续 Context 支持 `c.GetSegments[message.ImageSegment]()` 等类型筛选。读取引用和转发见[读取入站引用](inbound-references.md)。

## 会话 SID

会话 SID 使用 `实例:类型:会话ID[#话题]`，消息句柄形如 `main:group:-100123#42/777`。给某个用户发私聊时，用 `message.SID(c.Instance(), message.ChatPrivate, userID, "")` 构造目标。

读取旧存储中的场景字符串时，可用 `message.ChatNameOther`、`message.ChatNamePrivate`、`message.ChatNameGroup`、`message.ChatNameChannel` 匹配场景。判断频道用 `c.ChatType() == message.ChatChannel`。
