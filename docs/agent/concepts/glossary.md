# AlonaBot 术语表

本表是项目领域词的唯一出处：代码命名、注释和文档都使用这里的叫法，同一个概念只用一个名字。新概念先在相关指南或协议定义中确定名字，再补进本表，然后进入代码。

| 术语 | 含义 |
| --- | --- |
| Core | 宿主进程 |
| 插件（Plugin） | 独立进程运行的插件 |
| 同进程模式 | Core 和代码登记的组件运行在同一 Go 进程。嵌入时由宿主管理进程和 HTTP Server，已安装组件仍使用独立进程。 |
| 终端控制台（Console） | `alonabot run --console` 与 `embedded.Console()` 提供的内置本地对话适配器，用于在交互终端内直接收发消息与点击回调按钮。 |
| 控制台日志 | Core 写往 stderr 的人类可读文本日志格式，与是否启用终端控制台相互独立。 |
| Adapter | 平台适配器 |
| Adapter 实例（Instance） | 一个已配置的平台账号接入 |
| 独立 Bot | 由 `adapter.NewBot` 在宿主进程中直接启动的单个 Adapter 实例。 |
| Session | Core 与一个插件进程之间的一次认证连接 |
| 工具常驻可见（Always-visible tool） | Agent 在本轮直接向模型提供完整工具定义。延后可见的工具可通过 ToolSearch 按需加载，两者都受工具访问范围和管理员策略约束。 |
| 对话轮次（Turn） | Agent 在目标聊天会话内排队、执行和自动交付的一次对话，沿用 RunID 标识。`turn.Request.Session` 指聊天 SID。 |
| 轮次句柄（Turn handle） | 插件按 RunID 查询和控制轮次的入口。FollowUp 排队新轮次，Steer 向当前轮次追加输入。 |
| 生效配置 | Core 当前确认的完整基础配置及其秘密路径、校正记录，普通重启和休眠唤醒继续使用。 |
| 修订号（配置） | 标识生效配置的版本，供并发编辑检查与配置发布核对；独立于程序代次。 |
| 代次初始配置 | 某个代次最初提交的配置快照，回滚到该代次时恢复。 |
| Generation（代次） | 插件程序、配置与数据的一次已提交组合 |
| 操作策略键（Tool Operation Key） | 组件 ID 与完整操作名组成的持久策略身份，例如组件下的 `agent/shell` 或 `mcp/server/tool`；展示名称变化时保持该身份。 |
| 官方组件 | ID 与独立仓库来源登记在 `official.yaml` 的组件 |
| 预装组件 | 官方组件中登记在 `preinstall.yaml`、随整合发行收录并在首次启动时安装启用的组件 |
| SID | 会话字符串，格式为 `实例:类型:会话ID[#话题]`。 |
| Target | 发送目标，定义见 [identity.proto](../../../contracts/proto/alonabot/v1/identity.proto) |
| Actor | 事件触发者，定义见 [identity.proto](../../../contracts/proto/alonabot/v1/identity.proto) |
| Route | 插件注册的路由 |
| Handler | 处理函数 |
| Hook | 收发前后的拦截点 |
| 登记建造者（Registration builder） | 从组件或子插件的登记入口返回，链式设置一个声明并通过 `Handle` 绑定处理函数。 |
| MessageChain | 一次逻辑发送的消息 |
| Segment | MessageChain 中的片段 |
| 消息摘要 / message summary | 日志中描述一条消息或事件的单行文本，不含媒体数据 |
| Span（调用步骤） | Trace 中的一次执行或等待，具有 `span_id`、可选父步骤、观测起止和状态。 |
| 日志归属 | 日志所属的组件及可选调用。默认日志可从当前 goroutine 的回调登记取得来源和调用编号。 |
| 日志位置（Log location） | 稳定日志标识 `record_id` 对应的文件卷号、字节偏移和长度。 |
| 采集缺口（Capture gap） | 已观测到追踪数据丢失、过期或无法恢复的时间或文件范围。 |
| 追踪快照水位（Trace snapshot sequence） | 一次主列表查询可见的提交序号。后续页用它冻结新增成员，实时连接用它续读更新。 |
| 日志位置修复代次（Log location revision） | 日志文件变短并重建索引时推进的代次，用于让旧分页或续传游标明确失效。 |
| MediaRef | 已上传媒体的引用 |
| IncomingMedia | 入站媒体描述 |
| Grant | 签发给其他插件 Session 的读取权限及可选的指定目标发送权限 |
| Pending | 待激活的配置或代次 |
| Active | 当前生效的代次 |
| Budget | 准入字节预算 |
| Deadline | 绝对截止时刻 |
| Journal | Core 在 `state.sqlite` 中为一次候选操作保存的身份、阶段和资源引用，准备、清理和崩溃后的恢复都依据它进行。见 [`internal/core/journal`](../../../internal/core/journal) |
| 运行队列 | `slots.Queue`。组件的启动、停止、重载和休眠，以及设置发布，都在其中逐个执行。 |
| 根事件 | Router 直接派发给 Handler 的入站事件，例如命令、消息和按钮点击。插件在 Handler 中发起的调用、HTTP 请求和定时任务不是根事件。 |
| 活动引用 | 表示组件还有一项工作没有结束的计数。登记时得到释放函数，全部释放前组件不会因空闲停止。 |
| 进程树 | 组件的领头进程及其全部后代进程。只有整棵进程树退出，才算组件进程已停止。 |
| 运行槽 | 组件运行槽是 `internal/core/component/slots` 为每个运行中的组件保存的记录，持有它的进程或同进程入口、监听器和 Session，全部归还后才能启动替代者。`scheduler` 与 `router` 中的运行槽是执行名额：同一任务或同一会话中同一用户的上一次执行结束前，后一次不会开始。 |
| 定义（Definition） | 平台功能的类型化来源：名称、版本与载荷 Go 类型；权限定义按名称标识。 |
| 声明（Declaration） | 定义在 Adapter 注册描述中的投影。 |
| 实现（Implementation） | Adapter 实例处理某项平台功能的方法。 |
| 注册表（Registry） | 将定义绑定到实例方法，冻结后为一次 Session 提供声明、操作发现和分发。 |
| 支持策略（Format Policy） | 影响格式支持判断的来源与限额。 |
| 独立片段 | 可作为一条平台消息发送的片段 |
| 附着片段 | 依附同链内容的引用或按钮。 |
| 元数据（Metadata） | 展示用途与例子等说明。 |
| 资源（Resource） | 载荷中需要 Core 处理的媒体、引用、按钮或消息链节点，由定义 Schema 的 `x-alonabot-resource` 注解定位。 |
| 投影（Projection） | 从定义推导的声明、Schema、编解码或查询结果。 |
| 回执（Receipt） | 按物理操作记录完整结果、输入片段下标并汇总逻辑发送状态。 |

## 术语详解

### 命令动态可用性（Command availability）

路径命令通过静态策略后，提供方在 `AvailableWhen` 中结合 `CheckContext` 提供的可信身份、会话和当前业务状态，判断命令是否可见、可执行。

### 休眠水合（Suspended Hydration）

Core 重启时校验已安装包与已提交路由快照，恢复文案、动态操作目录及调度计时器，保持组件 SUSPENDED；请求或任务到期后按需唤醒。

### Trace（调用追踪）

一次根调用及其派生步骤，使用 `trace_id` 识别。同一入站事件可触发多个根，按事件 ID 关联。Core 起点将标识放入调用上下文并登记执行协程，关闭持久化时日志仍可关联调用。

### 候选（Candidate）

程序更新、显式重载或需要重启的配置变化过程中尚未提交的代次：复制出的受管数据库和用它启动的新 Session。提交后成为 Active；提交前失败则丢弃，用旧代次恢复运行。流程见[设计导读](state-generations.md#状态代次与更新)

### 组件资源

组件身份、配置 Schema、翻译、载荷 Schema、Handler 参数名与静态文件等启动输入。资源来源和缺省值见[普通 Go 构建的组件资源](https://alonabot.github.io/docs/tutorial/embedded#普通-go-构建的组件资源)。
