# 消息归档与平台补拉

本页说明 `sdk/history` 的本地归档查询、平台补拉、覆盖区间与访问权限，面向读取会话历史的插件作者与实现 `HistoryReader` 的 Adapter 作者。
更新时机：归档查询、补拉接口或访问规则变化时。

Profile 的归档策略由管理端设置，见[消息归档策略](../management/conversations/profiles.md#消息归档策略)。

## 本地查询

群日报插件可调用 `history.Query(c, history.QueryRequest{Session: c.Session(), Since: start, Until: end, Limit: 100})`。时间区间左闭右开，按毫秒和记录键升序返回；将 `Next` 传给下一次的 `After`，保留其他筛选条件。

`SenderID` 精确匹配，`Keyword` 匹配文本和 Markdown，`SegmentType` 使用 `Segment` 分支名。`Get(c, session, platformID)` 可取单条或撤回墓碑。两者只访问本地归档，未启用返回 `FailedPrecondition`。

## 查询结果

`Query` 和 `Pull` 返回 `*history.Page`，`Get` 返回 `*history.Record`。记录中的 `Time` 使用 `time.Time`，`Chain` 使用 `message.Chain`，墓碑的 `Deleted` 为真且 `Chain` 为空。

本地页的 `Coverage.Gap` 按会话汇总本进程启动或最近清除以来的写入失败，`First`、`Last`、`Count` 分别表示首次时间、最近时间和次数。该摘要覆盖整个会话，缺口为零也无法证明历史完整。

## 平台补拉能力

`SupportsPull(c, session)` 向实例查询能力。Adapter 实现 `sdk/adapter.HistoryReader`，通过 `SupportsHistory(message.ChatType)` 声明支持的会话类型，QQ 官方普通群应返回 false。

`PullHistory(context.Context, history.PullRequest) (*history.Page, error)` 只在显式补拉时执行；将 `NextToken` 传给下一次的 `Token`。平台不支持返回 `Unsupported`，成功空页表示本页无记录，部分成功同时返回页面和 `errcode` 错误。

关闭归档仍可补拉，结果直接返回。

平台只填写可证实的 `Coverage.Since`、`Coverage.Until`，确认完整覆盖请求范围时才设 `Coverage.Complete`。部分页伴随错误时完整标记为假。首末消息时间无法证明中间连续。

## 归档访问与清除

开启即授权所有已安装插件读取该归档；`sdk/conversation` 仍按插件隔离。模型工具及其派生服务只可查当前会话，禁止清除。管理员命令调用 `history.ClearCurrent(c)` 后立即清除父事件会话的长期正文，保留墓碑；清除前发起的补拉失去写入资格，新补拉可重新归档。
