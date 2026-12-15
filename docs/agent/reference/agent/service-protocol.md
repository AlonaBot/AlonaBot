# Core 通用接口与传输规范

Core 已实现下列通用运行时，通过认证 Session 的能力交集检查发现与流式请求。

## 普通方法

使用 `rpc.JSON[In, Out](target)` 或 `rpc.Proto[In, Out](target)` 声明普通方法，提供方通过 `owner.RPC(method).Handle(handler)` 登记，调用方通过 `method.Call(ctx, in)` 获取结果。

Handler 接收 `*sdk.RPCContext`，传入 `c` 或 `c.Context()` 都可继承当前父调用，关联在 Handler 返回时撤销。普通方法与流式方法都可同时返回有效结果和业务错误。

## 消息归档与平台补拉

### 本地查询

群日报插件可调用 `history.Query(c, history.QueryRequest{Session: c.Session(), Since: start, Until: end, Limit: 100})`。时间区间左闭右开，按毫秒和记录键升序返回；将 `Next` 传给下一次的 `After`，保留其他筛选条件。

`SenderID` 精确匹配，`Keyword` 匹配文本和 Markdown，`SegmentType` 使用 `Segment` 分支名。`Get(c, session, platformID)` 可取单条或撤回墓碑。两者只访问本地归档，未启用返回 `FailedPrecondition`。

### 查询结果

`Query` 和 `Pull` 返回 `*history.Page`，`Get` 返回 `*history.Record`。记录中的 `Time` 使用 `time.Time`，`Chain` 使用 `message.Chain`，墓碑的 `Deleted` 为真且 `Chain` 为空。

本地页的 `Coverage.Gap` 按会话汇总本进程启动或最近清除以来的写入失败，`First`、`Last`、`Count` 分别表示首次时间、最近时间和次数。该摘要覆盖整个会话，缺口为零也无法证明历史完整。

### 平台补拉能力

`SupportsPull(c, session)` 向实例查询能力。Adapter 实现 `sdk/adapter.HistoryReader`，通过 `SupportsHistory(message.ChatType)` 声明支持的会话类型，QQ 官方普通群应返回 false。

`PullHistory(context.Context, history.PullRequest) (*history.Page, error)` 只在显式补拉时执行；将 `NextToken` 传给下一次的 `Token`。平台不支持返回 `Unsupported`，成功空页表示本页无记录，部分成功同时返回页面和 `errcode` 错误。

关闭归档仍可补拉，结果直接返回。

平台只填写可证实的 `Coverage.Since`、`Coverage.Until`，确认完整覆盖请求范围时才设 `Coverage.Complete`。部分页伴随错误时完整标记为假。首末消息时间无法证明中间连续。

### 归档访问与清除

开启即授权所有已安装插件读取该归档；`sdk/conversation` 仍按插件隔离。模型工具及其派生服务只可查当前会话，禁止清除。管理员命令调用 `history.ClearCurrent(c)` 后立即清除父事件会话的长期正文，保留墓碑；清除前发起的补拉失去写入资格，新补拉可重新归档。

## 服务发现

```text
rpc.Discover(ctx, rpc.Filter{InputSchemaID: inputID})
```

`Filter` 按输入／输出 Schema ID 及版本筛选。

`Descriptor` 包含完整服务目标、插件 ID、route ID、priority、输入／输出 Schema 和流式／重入／optional 声明。发现结果限定为当前调用身份可访问的有效服务，并覆盖可被按需唤醒的注册快照；排除停用或未安装插件，发现过程不唤醒插件。结果按 `(priority, plugin_id, route_id)` 排序。

调用方应按已知输入与输出 Schema 选择服务，并用匹配该服务契约的 `rpc.JSON` 或 `rpc.Proto` 声明调用。

AI 阶段通过共享 Schema 识别，阶段定义保存在 Agent 契约中。

## 受控回调重入

```text
owner.RPC(method).Reentrant().Handle(handler)
owner.RPC(method).Priority(10).Handle(handler)
owner.RPC(method).Optional().Handle(handler)
RPCContext.Reentrant() bool
```

- 服务显式声明可重入。
- 重入调用继续检查直接调用方、权限、调用深度、期限和有效 Session。
- 普通服务保留原有调用环检查。
- allowlist 支持已有角色别名 `@agent`，由 Core 按当前安装身份解析。
- `c.Reentrant()` 在本次调用的祖先插件链已包含接收方自身 ID 时返回 true。
- `Optional()` 声明允许调用方在调用级错误时跳过本服务，缺省为 required；`Descriptor.Optional` 返回该声明。Core 只保存和回传 optional，跳过策略由调用方执行。

由此支持 `A → Agent.Run → A 的钩子／工具服务`，授权范围由 A 的服务声明决定。

## 通用流式服务

```text
rpc.StreamJSON[In, Delta, Out](target)
owner.RPCStream(declaration)
declaration.Call(ctx, in, onDelta)
```

服务端 Handler：

```text
func(c *sdk.RPCContext, in In, emit func(Delta) error) (Out, error)
```

传输规范采用已有双向 REQUEST／RESPONSE：

- 初始请求保持在途，终态 RESPONSE 返回最终结果。
- 提供方通过与原调用绑定的增量交付接口发送数据。
- Core 根据认证 Session 和在途父调用定位接收方。
- 接收方处理完成后确认本段，`emit` 随后返回，形成背压。
- 增量按调用内顺序交付，使用独立序号。
- `onDelta` 返回错误时取消流式调用，返回值保留本地错误及已收到的远端错误。
- 取消、超时、断链沿用原调用链。
- 最终结果和错误允许同时存在。
- 沿用既有帧大小、在途预算及期限规则。

Core 广告服务发现、角色别名授权、重入和流式传输四项 capability，版本均为 1。提供方的 stream_id 由 Core 分配，并与接收方 SDK 的关联 ID、认证 Session 和在途父调用绑定。伪造 ID、序号错乱或调用结束后的增量返回具体错误。
