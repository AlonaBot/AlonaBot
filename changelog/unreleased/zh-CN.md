# 未发布

### Added

- 扩展格式和扩展事件直接携带媒体、引用、按钮与消息链资源，定义 Schema 的 `x-alonabot-resource` 注解供 Core/SDK 共用；`message.FromFormat` 与类型化编码使用相同原生 JSON，Chain JSON 通过 `type/value` 保留片段身份。发送、编辑和预检统一处理资源，入站及 Hook 按接收 Session 快照逐插件授权，重载后排队事件保留原定义。见[原生扩展资源](../../docs/zh-CN/reference/agent/outbound-messages.md#原生扩展资源)。

- 新增 Adapter 的 `Receipt` 完整物理回执汇总、扩展/事件/动作/权限四类类型化定义及标准事件构造器；`Descriptor.Validate` 在握手前汇总声明错误。升级共享定义包可改用 `message.DefineExtension`、`sdk.DefineAdapterEvent`、`action.Define`、`sdk.DefinePermission`；动作调用保留 JSON 原文、类型化结果及安全错误。用法见[类型化定义](../../docs/zh-CN/reference/agent/outbound-messages.md#在共享包定义平台功能)。

- 入站引用可携带原消息快照，SDK 事件与 PreEvent 保留正文、来源和时间，Core 校验归属并递归授权媒体，发送时省略快照 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- 新增管理端点 `GET /api/v1/core/telemetry?window=5m|15m|30m`，提供宿主机摘要、Core 与各组件进程树的实时 CPU%、常驻内存（RSS）、运行时长、按角色汇总及 30 分钟纯内存历史采样；`GET /api/v1/core` 响应补充 `started_at` ([#350](https://github.com/AlonaBot/AlonaBot/pull/350))。
- 新增 Core 生命周期管理与原子自更新端点：`GET /api/v1/core/lifecycle`、`POST /api/v1/core/lifecycle/restart`、`POST /api/v1/core/lifecycle/shutdown`、`GET /api/v1/core/update/status` 与 `POST /api/v1/core/update/apply`，支持运行形态检测、在途任务并发 409 互斥、SHA256 与 `--version` 预检、`.bak` 备份替换及跨平台平滑重启。Windows 自更新在具备中断恢复流程前关闭，请在宿主机更新发行归档 ([#352](https://github.com/AlonaBot/AlonaBot/pull/352))。
- 富消息发送可通过 `sdk.RequireOriginalSegmentIndexes()` 要求原始片段回执；任一 BeforeSend 改链时，Core 在平台副作用前明确拒绝，交互和定时发送使用同一保证 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- 插件可按目标实例查询出站格式、扩展用途与例子及组合规则，并通过 `sdk.DescribeMessage`、`sdk.CheckMessage` 或对应 Context 方法执行只读查询和预检。旧 Adapter 的标准格式保留 `unknown`，已有文本限额继续可读 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- Adapter 预检保留来源类别并使用 Core 授权后的可信 MIME，全程只读 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- `sdk/tool.ConfirmRequired` 可在操作策略为 `allow` 时要求可信交互用户确认；`deny` 优先拒绝，原 `Confirm` 和发送入口保持现行策略语义 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。

### Fixed

- Agent 的消息事件在 Raw 处理器之前执行，避免任意消息监听提前消费提及、私聊或唤醒词消息；路径命令和全部五种文本匹配继续优先，Agent 返回停止传播后跳过后续 Raw 与消息事件 ([#378](https://github.com/AlonaBot/AlonaBot/pull/378))。
- Core 在推进接收游标前校验普通入站消息链，并复检 PreEvent 返回的消息结构，防止畸形实体范围进入插件 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- 平台发送部分失败且回复关联写入同时失败时，调用方收到两个错误原因和已有回执，保留原平台错误码与 trace ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- 取消源码构建或停止 Core 时回收受管 Go 命令及编译后代，确认进程树清空后才释放构建锁和暂存目录 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- 异步安装／更新任务在失败时保留受影响组件与 warning；`command.Get` 同时返回有效菜单条目与原错误 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- AI Hook 的空观察者在注册时报告 `handler is nil`，避免执行时才触发空函数 panic ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- `plugintest.Connect` 按实际发送的会话记录 Adapter 身份，跨平台发送时与实例、账号保持一致 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- 管理与恢复场景可以再次构建当前版本的测试包和 Core；场景或 CI 脚本变动时会实际构建夹具，单独修改官方源清单也会执行初始化检查 ([#355](https://github.com/AlonaBot/AlonaBot/pull/355))。
- 严格原片段回执检查在补齐引用目标后比较 Hook 回传，允许 SDK 等值往返，继续拒绝真实改链 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- Core 自动添加引用、提及、前缀或封装合并转发后，发送回执保留调用方原始片段下标，避免部分成功时误选补发片段 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- 出站格式查询按实例的 `message.reference` 能力更新 quote 支持状态 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。

### Changed

- **协议升级至 2.0**。Core、插件、Adapter、Agent 和 WebUI 须配套 SDK 重新构建；旧主版本认证后收到 `FAILED_PRECONDITION: protocol major version mismatch`。Protobuf 包路径和既有载荷 Schema 版本保留。编辑正文新增单条已声明扩展及可选按钮，沿用一次 Editor 调用、完整回执错误与失败租约回收。

- **Adapter SDK 源码接口变更**。通过 `Registry[I]` 绑定定义，`Adapter[I].Start` 返回具体实例。将 `Instance.Send` 迁移到标准 Sender 或 `ChainSender`，将手写预检和动作迁移到 `WithCheck` 和 `HandleAction`，并通过 `HTTPProvider` 提供托管路由。SDK 每次启动冻结一个快照，逐段发送自动汇总回执。Core 在签发按钮和创建媒体租约前校验 Hook 改写的最终链。见[注册 Adapter 实现](../../docs/zh-CN/reference/agent/outbound-messages.md#注册-adapter-实现)。
- Core 与 Adapter 需用配套源码构建。内部发送与预检请求 `AdapterSendRequest.markdown_reply` 新增可选渲染指令，使自动回复前缀与通用 Markdown 正文在同一次平台发送中合并，并保留实体和原片段回执。本轮协议已统一升级为 2.0。

- **SDK 源码接口变更**：`sdk/bus` 与 Core 内部同名包改为 `pubsub`；`sdk.Context` 按命令、事件、Rule、服务、任务、订阅、Hook 和延续拆分。插件需按回调类型更新参数，等待消息改用 `ContinuationContext`；迁移示例见[源码开发](../../docs/zh-CN/development/contexts.md#按回调选择-context)。协议与投递语义保持原样 ([#354](https://github.com/AlonaBot/AlonaBot/pull/354))。
- 支持组件配置按字段热更新或重启，新增独立配置修订、幂等应用与状态核对；保留 Profile 即时覆盖和原始代次回滚 ([#358](https://github.com/AlonaBot/AlonaBot/pull/358))。
- **库模式不兼容变更**：库模式入口从模块根包 `github.com/AlonaBot/AlonaBot` 移到 `github.com/AlonaBot/AlonaBot/embedded`，函数、选项与行为不变。宿主程序将 import 改为 `github.com/AlonaBot/AlonaBot/embedded`，并把 `alonabot.Run`、`alonabot.Start`、`alonabot.Plugin`、`alonabot.DataDir`、`*alonabot.Core` 等引用改为 `embedded.` 前缀；`alonabot build` 改按 main 包是否 import 该包识别库模式应用。`plugintest` 的用法不变 ([#376](https://github.com/AlonaBot/AlonaBot/pull/376))。
