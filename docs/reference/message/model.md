# 消息模型

本页说明会话 SID、入站引用与合并转发的快照规则，以及扩展格式与扩展事件中原生资源的标注、定位、入站校验与出站准备，面向维护消息链路与 SDK 的贡献者。
更新时机：SID 格式、引用快照与转发读取、资源注解、定位规则或资源检查变化时。

消息片段的构造与读取见文档站的[消息](https://alonabot.github.io/docs/tutorial/messages)与[媒体、转发与引用](https://alonabot.github.io/docs/advanced/media)。

## 会话 SID

会话 SID 的格式为 `实例:类型:会话ID[#话题]`。消息句柄在 SID 后加平台消息 ID，例如 `main:group:-100123#42/777`。

## 入站引用

入站 `ReferenceSegment.snapshot` 是可选的 `ForwardItem`，保存被引用消息的消息链，以及平台实际提供的作者和时间。Telegram 可以在同一会话的回复事件中携带快照。平台只提供消息标识时，由 Adapter 查询引用内容。

### 快照归属与媒体授权

- **归属检查**：Core 在入站事件、节点查询结果和 PreEvent 回传时，检查快照是否属于当前目标。
- **媒体**：快照中的媒体与普通入站媒体一样递归登记，签发受 Session 和目标限制的令牌。
- **身份**：快照中的作者只说明内容来源，本次调用的 Actor 和权限不变。
- **发送引用**时，SDK 只编码原消息句柄，省略快照。

### 读取合并转发

合并转发只有资源 ID、没有正文时，SDK 按资源 ID 读取整份转发。混合转发保留已有正文的节点，把查到的节点放回原位置。

单个节点读取失败时，保留该节点的 ID，并返回包含片段和节点位置的错误。已取得的内容与错误一起返回。

扩展资源在入站边界的校验见[入站资源校验](#入站资源校验)。

## 原生扩展资源

扩展格式与扩展事件可直接包含 `message.MediaSource`、`ReferenceSegment`、`ButtonsSegment` 和 `Chain`。扩展本身的定义方式见[平台特有的事件和消息片段](https://alonabot.github.io/docs/develop/adapter-extensions#平台特有的事件和消息片段)。

### Schema 注解

Schema 推导在这些类型的节点写入 `x-alonabot-resource`，例如 `{"type":"media","version":1}`；数组、map 和指针保留原有形状，可空资源的 `null` 原样保留。Core 与 SDK 共用该定义 Schema 的编译、精确数值校验和资源定位。

编码后的载荷使用原生 JSON 字段，媒体来源沿用 `MediaRef`、`Incoming`、`MIME` 等字段名。

Chain 的 JSON 为带 `type` 和 `value` 的片段数组，例如 `[{"type":"text","value":{"Text":"hello","Entities":null}}]`。`message.StandardFormats()` 继续提供 Agent 工具使用的既有形状和来源选项。

### 资源定位

资源定位沿 `properties`、`items`、`prefixItems`、`additionalProperties` 和指向本地 JSON Pointer 的 `$ref` 到资源节点，节点内部由对应资源模型处理。同一载荷位置的同类资源声明合并后只交接一次，冲突声明在编译期报告具体位置。

注册拒绝同一载荷位置的静态引用环；锚点引用、动态引用和嵌套 Schema ID 的定位限制只作用于资源及通往资源的路径，普通分支继续使用共享解析器认可的引用语法与动态作用域。资源外的 `oneOf`、`anyOf`、`allOf` 在注册边界拒绝；chain 内的片段联合及嵌套扩展由链处理流程解释。定义形状变化须增加版本。

### 入站资源校验

扩展格式、扩展事件、引用快照与节点查询的内部链共用定义 Schema 上的资源注解。Emit 或 EmitBatch 交付并登记平台入站对象后，排队事件在内存中保留接收 Session 的只读定义快照。逐插件准备入站媒体时，以及每次 PreEvent 回传后，Core 都按该快照重新校验和授权。

Adapter 重载后，重载前排队的事件继续使用当时的定义；媒体读取沿原实例的生命周期与既有 TTL 执行。

PreEvent 可删除、重排或复制数组项，Core 按令牌身份恢复来源，未知令牌或其他 Session 的令牌被拒绝。调试注入同样校验扩展资源，并拒绝登记平台 incoming。

### 发送与编辑前的检查

发送、编辑及 Adapter 的只读组合检查按目标实例的冻结定义处理资源。每次 BeforeSend 返回后及最终副作用前，Core 补齐引用、校验结构和格式/来源策略，授权全部媒体并提供可信 MIME，必要时执行只读组合预检。实际发送与编辑才签发按钮和准备媒体租约；失败或取消释放已取得租约。

Adapter 收到同一原生 JSON 中的已准备来源和按钮 token。公开 Sources 描述调用者可用来源；Core 为本次操作解析出的 `platform_file` 保留其既有授权。

### 收发方向

扩展格式由同一份类型化定义登记收发方向。

- **只接收**的格式不出现在发送格式查询中，直接发送时被 Core 拒绝。
- **只发送**的格式不能由 Adapter 事件作为入站数据上报。
- **引用快照**中的扩展格式按入站方向校验。

原生 Codec 只转换格式，不授予媒体或按钮权限，资源仍由 Core 校验。
