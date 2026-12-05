# 未发布

### Added

- 新增 Adapter 的 `Receipt` 完整物理回执汇总、扩展/事件/动作/权限四类类型化定义及标准事件构造器；`Descriptor.Validate` 在业务准备前汇总声明错误，失败经认证握手后向 Core 回传注册阶段诊断。升级共享定义包可改用 `message.DefineExtension`、`sdk.DefineAdapterEvent`、`action.Define`、`sdk.DefinePermission`，扩展通过 `adapter.ExtensionFrom` 直接注册同一份共享定义，现有注册入口继续可用；动作调用保留 JSON 原文、类型化结果及安全错误，协议版本保持不变。用法见[类型化定义](../../docs/zh-CN/reference/agent/outbound-messages.md#在共享包定义平台功能)。
- SDK 按 Rule、权限、事件、独立消息操作、翻译、组件目录与 Profile 配置归类到对应子包，原顶层入口保留兼容别名和薄包装。新增 `rule.FromAdapters` 与 `rule.FromAdapterIDs` 按任一平台筛选，支持与 `rule.Any` 组合；Handler 方法和独立后台调用保持各自的父调用、取消与部分成功语义。

- 入站引用可携带原消息快照，SDK 事件与 PreEvent 保留正文、来源和时间，Core 校验归属并递归授权媒体，发送时省略快照 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- 新增管理端点 `GET /api/v1/core/telemetry?window=5m|15m|30m`，提供宿主机摘要、Core 与各组件进程树的实时 CPU%、常驻内存（RSS）、运行时长、按角色汇总及 30 分钟纯内存历史采样；`GET /api/v1/core` 响应补充 `started_at` ([#350](https://github.com/AlonaBot/AlonaBot/pull/350))。
- 新增 Core 生命周期管理与原子自更新端点：`GET /api/v1/core/lifecycle`、`POST /api/v1/core/lifecycle/restart`、`POST /api/v1/core/lifecycle/shutdown`、`GET /api/v1/core/update/status` 与 `POST /api/v1/core/update/apply`，支持运行形态检测、在途任务并发 409 互斥、SHA256 与 `--version` 预检、`.bak` 备份替换及跨平台平滑重启。Windows 自更新在具备中断恢复流程前关闭，请在宿主机更新发行归档 ([#352](https://github.com/AlonaBot/AlonaBot/pull/352))。
- 富消息发送可通过 `sdk.RequireOriginalSegmentIndexes()` 要求原始片段回执；任一 BeforeSend 改链时，Core 在平台副作用前明确拒绝，交互和定时发送使用同一保证 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- 插件可按目标实例查询出站格式、扩展用途与例子及组合规则，并通过 `sdk.DescribeMessage`、`sdk.CheckMessage` 或对应 Context 方法执行只读查询和预检。旧 Adapter 的标准格式保留 `unknown`，已有文本限额继续可读 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- Adapter 可通过 `Descriptor.Formats`、`Descriptor.Combinations`、`Extension.Describe` 和可选 `MessageChecker` 公布现行能力与组合校验。预检保留来源类别并使用 Core 授权后的可信 MIME，无媒体取件或平台发送 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。
- `sdk/tool.ConfirmRequired` 可在操作策略为 `allow` 时要求可信交互用户确认；`deny` 优先拒绝，原 `Confirm` 和发送入口保持现行策略语义 ([#351](https://github.com/AlonaBot/AlonaBot/pull/351))。

### Fixed

- 共享扩展的 `Describe` 在调用时保存示例 JSON 快照与原始编码错误，后续复用输入或修改 `Descriptor` 返回字节保持注册示例不变。
- 无效 Adapter 声明在 TCP 和 stdio 下经现有认证与 `SESSION_ERROR` 保留 REGISTER 阶段及类型化错误码；重复事件按名称、扩展和动作按名称及版本诊断，完整原因留在 Adapter 本地，并在运行锁及业务准备前结束。
- 类型化载荷 Schema 保留具名嵌入的对象层次及实际 JSON 编码；声明校验独立汇总组合与权限引用错误，坏扩展示例只按定义校验。回执按首次出现顺序去重逻辑消息 ID，并在记录时复制输入切片，全部物理操作继续保留。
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

- **SDK 源码接口变更**：`sdk/bus` 与 Core 内部同名包改为 `pubsub`；`sdk.Context` 按命令、事件、Rule、服务、任务、订阅、Hook 和延续拆分。插件需按回调类型更新参数，等待消息改用 `ContinuationContext`；迁移示例见[源码开发](../../docs/zh-CN/development/contexts.md#按回调选择-context)。协议与投递语义保持原样 ([#354](https://github.com/AlonaBot/AlonaBot/pull/354))。
- 支持组件配置按字段热更新或重启，新增独立配置修订、幂等应用与状态核对；保留 Profile 即时覆盖和原始代次回滚 ([#358](https://github.com/AlonaBot/AlonaBot/pull/358))。
- **库模式不兼容变更**：库模式入口从模块根包 `github.com/AlonaBot/AlonaBot` 移到 `github.com/AlonaBot/AlonaBot/embedded`，函数、选项与行为不变。宿主程序将 import 改为 `github.com/AlonaBot/AlonaBot/embedded`，并把 `alonabot.Run`、`alonabot.Start`、`alonabot.Plugin`、`alonabot.DataDir`、`*alonabot.Core` 等引用改为 `embedded.` 前缀；`alonabot build` 改按 main 包是否 import 该包识别库模式应用。`plugintest` 的用法不变 ([#376](https://github.com/AlonaBot/AlonaBot/pull/376))。
