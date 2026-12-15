# 原生扩展资源

本页说明扩展格式与扩展事件中媒体、引用、按钮和消息链资源的 Schema 标注、定位、入站校验与出站准备，面向定义平台扩展的组件作者与维护者。
更新时机：资源注解、定位规则或资源门禁变化时。

扩展格式与扩展事件可直接包含 `message.MediaSource`、`ReferenceSegment`、`ButtonsSegment` 和 `Chain`。扩展本身的定义方式见[在共享包定义平台功能](../sdk/platform-definitions.md)。

## Schema 注解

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

## 资源定位

资源定位沿 `properties`、`items`、`prefixItems`、`additionalProperties` 和指向本地 JSON Pointer 的 `$ref` 到资源节点，节点内部由对应资源模型处理。同一载荷位置的同类资源声明合并后只交接一次，冲突声明在编译期报告具体位置。

注册拒绝同一载荷位置的静态引用环；锚点引用、动态引用和嵌套 Schema ID 的定位限制只作用于资源及通往资源的路径，普通分支继续使用共享解析器认可的引用语法与动态作用域。资源外的 `oneOf`、`anyOf`、`allOf` 在注册边界拒绝；chain 内的片段联合及嵌套扩展由链处理流程解释。定义形状变化须增加版本。

## 入站资源校验

扩展格式、扩展事件、引用快照与节点查询的内部链共用定义 Schema 上的资源注解。Deliver 登记平台入站对象后，排队事件在内存中保留接收 Session 的只读定义快照；逐插件 PrepareIncoming 及每次 PreEvent 回传均按该快照重新校验和授权。

Adapter 重载后，重载前排队的事件继续使用当时的定义；媒体读取沿原实例的生命周期与既有 TTL 执行。

PreEvent 可删除、重排或复制数组项，Core 按令牌身份恢复来源，未知令牌或其他 Session 的令牌被拒绝。调试注入同样校验扩展资源，并拒绝登记平台 incoming。

## 发送与编辑前的检查

发送、编辑及 Adapter 的只读组合检查按目标实例的冻结定义处理资源。每次 BeforeSend 返回后及最终副作用前，Core 补齐引用、校验结构和格式/来源策略，授权全部媒体并提供可信 MIME，必要时执行只读组合预检。实际发送与编辑才签发按钮和准备媒体租约；失败或取消释放已取得租约。

Adapter 收到同一原生 JSON 中的已准备来源和按钮 token。公开 Sources 描述调用者可用来源；Core 为本次操作解析出的 `platform_file` 保留其既有授权。
