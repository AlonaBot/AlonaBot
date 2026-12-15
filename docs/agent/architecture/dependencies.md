# 依赖方向与检查

本页列出模块之间允许的 import 边及对应的检查方式，面向新增包、新增跨包 import 或审查依赖改动的贡献者。
更新时机：新增顶层包、改变模块边界或调整允许的依赖边时。

## 依赖方向

`A -> B` 表示 **A 的 Go 源码 import B**（静态依赖，含测试代码），不表示运行时调用或数据流。「模块」指上表每一行的路径前缀；同一模块内部的 import（如 `contracts/release -> contracts/manifest`、`sdk -> sdk/message`）不受限制。跨模块的边只允许下表列出的；标准库和已批准的第三方依赖不受此表限制。

仓库内全部测试与验证入口遵守同一依赖方向，包括独立测试 module、helper、fixture、overlay、构建子命令、CI 和发行、镜像、平台运行验收。禁止反向导入、下载源码、构建或启动上层应用（Agent、WebUI、实际平台 Adapter、业务插件）；这些应用的业务测试归各自仓库。Core、SDK 与协议测试可复用本仓示例或最小协议协作方，只验证本仓契约。整合发行继续收录正式组件资产，资产静态核对保持在发行构建与检查工具中。

| 允许的边 | 理由 |
| --- | --- |
| `internal/app -> internal/core/history`；`internal/core/history -> internal/core/{adapter,policy,profile,router,state/database}`、`internal/wire`、`contracts/{pb,validate}` | 装配独立归档库，按配置解析会话、校验父调用和管理员，通过实例发起补拉。Adapter 注册表持有写入接口，避免反向依赖。 |
| `sdk`、`sdk/adapter -> sdk/history`；`sdk/history -> sdk/internal/{convert,registry}`、`sdk/errcode`、`contracts/pb`、`internal/wire`；`sdk/history`、`sdk/internal/convert -> sdk/internal/historymodel -> sdk/message` | 插件和 Adapter 共用历史类型，转换层通过底层值类型避免循环依赖。 |
| `internal/core/httpproxy`、`internal/core/manage -> internal/core/adminauth` | HTTP 代理签发请求期管理页凭证，管理服务校验同一登记表中的插件与代次 |
| `internal/core/scheduler`、`internal/core/continuation`、`internal/app`、`plugintest -> internal/clock` | 同一时钟拥有调度与等待的 Now 和定时器；生产装配真实时钟，测试装配手动时钟 |
| `internal/core/state/component`、`internal/core/logging`、`internal/core/telemetry`、`internal/core/diagnostics`、`internal/pluginkit`、`scripts/release-check -> contracts/manifest` | 角色类型及常量共用单一定义，日志标签按角色拼写推导 |
| `internal/core/state/chat`、`internal/core/router`、`sdk/command`、`sdk/internal/convert -> contracts/command`；`internal/core/router`、`contracts/validate`、`sdk/message -> contracts/message` | 命令菜单模式、位置类别、命令执行结果与原生消息资源在契约层定义，数据库和协议边界保留字符串值 |
| `internal/wire -> contracts` | 帧内承载生成的 Envelope 类型 |
| `sdk/adapter`、`internal/core/adapter/remote -> internal/wire` | 独立 Bot 与 Core 共用 Adapter 标准事件的类型与载荷匹配规则。 |
| `internal/wire -> internal/tune`、`sdk/... -> internal/tune`、`internal/core/... -> internal/tune` | 读取调优参数的生效值 |
| `sdk/... -> contracts`、`sdk/... -> internal/wire`、`sdk/... -> internal/oslock` | SDK 复用协议实现和独占文件锁，分别锁定组件的 `runtime.lock` 和独立 Bot 的游标。 |
| `internal/core/... -> contracts`、`internal/core/... -> internal/wire`、`internal/core/... -> internal/oslock` | Core 侧协议、core.lock 与停机复制时临时持有 runtime.lock |
| `internal/app`、`internal/core/{manage,router,runtime,tool} -> internal/core/profile`；`internal/core/profile -> internal/core/state`、`-> internal/core/settings`、`-> contracts/configschema`、`-> internal/wire` | app 将 `profile.Reader` 传给 router、runtime、tool 和 history。管理 API 与固定服务建立配置文件快照，Router 复用准入和过滤的操作视图，runtime 读取覆盖并通知在线 Session，工具目录、调用与操作确认读取同次策略操作的覆盖及插件开关。Profile 通过回调读取 Schema，依赖状态库、Core 设置与协议契约 |
| `internal/core/{manage,message,scheduler,adapter/remote} -> internal/core/router` | manage 直接调用调试事件与命令菜单入口，message 将发送和编辑回执交给 Router，scheduler 经 `PluginFor` 核对当前 Session。Router 实现 `remote.Sink`，接纳事件并按实例启停菜单同步。 |
| `internal/core/idle -> internal/core/settings`、`-> internal/core/supervisor`、`-> internal/core/state/component`、`-> contracts/manifest`、`-> contracts/pb/alonabotv1`、`-> internal/tune`；`internal/app`、`internal/core/runtime -> internal/core/idle` | 装配和管理策略读取、活动与运行状态快照、调优值 |
| `internal/core/buttons -> internal/core/router` | 复用可信 Caller；message 与 router 通过函数注入接入 buttons |
| `internal/core/{broker,policy,tool} -> internal/core/router` | Service、命令策略、工具与 Router 派发共用权限匹配，访问顺序和拒绝结果由各调用方保留 |
| `internal/core/state -> internal/core/state/{database,migration}`；`internal/core/state/migration -> internal/core/state/database` | 状态库入口按顺序取得目录锁、打开连接、执行迁移并核对文件权限。迁移复用数据库事务，持有独立的历史表模型 |
| `internal/core/state -> internal/core/state/{admin,button,chat,component,conversation,policy,profile,schedule}`；各业务子包 `-> internal/core/state/database` | 在状态库内部，各业务子包只依赖 database，彼此不导入。database 与 migration 均不导入业务子包 |
| `internal/core/adminauth -> internal/core/state/admin`；`internal/core/buttons -> internal/core/state/button`；`internal/core/conversation -> internal/core/state/conversation`；`internal/core/{adapter/remote,options} -> internal/core/state/chat` | 装配时传入对应的业务 Store，选项来源复用聊天查询的类型和读取函数 |
| `internal/core/{manage,profile,router} -> internal/core/state/chat`；`internal/core/{manage,profile} -> internal/core/state/profile`；`internal/core/{manage,policy,tool} -> internal/core/state/policy`；`internal/core/scheduler -> internal/core/state/schedule`；`internal/core/policy -> internal/core/profile` | 跨域调用方经根 Store 同时访问各子包和组件记录；策略服务经 Profile 服务判定会话访问 |
| Core、CLI、端到端测试与场景模板 `-> internal/core/state/component` | 仅使用组件表的模块直接接收 `*component.Store`，装配传入 `store.Component`。跨子包调用方接收根 Store |
| `internal/core/state/component` 的外部集成测试 `-> internal/core/state` | 测试通过正式入口打开真实状态库，再访问组件 Store |
| Core、CLI 与端到端测试 `-> internal/core/state/database`；`internal/core/diagnostics -> internal/core/state/migration` | 调用方匹配共用错误。离线诊断复用状态文件名与引入配置修订的版本号 |
| `tests/e2e -> internal/core/state/policy` | 卸载测试写入并回读命令策略，验证仅清理数据时保留策略，完全清理时将其纳入清理预览 |
| `internal/core/state/database`、`internal/core/settings`、`internal/core/journal -> internal/core/logging` | 共用 Core 的 CRITICAL 级别记录状态库、设置与提交后故障；SDK 独立定义 `sdk.LevelCritical`，两侧共用协议的 `LogLevel` |
| `internal/core/gc`、`internal/core/manage`、`internal/core/supervisor -> internal/core/candidate`；`internal/core/candidate`、`internal/core/gc -> internal/core/config` | 数据库路径由候选资源包定义，配置快照文件名由配置包定义 |
| `internal/core/journal`、`internal/core/gc`、`internal/core/manage`、`internal/core/runtime -> internal/core/packages` | 共用不可变程序包目录的命名规则；安装包预检与已登记组件的启动和回退共用协议检查 |
| `internal/core/packages`、`internal/core/manage`、`internal/core/router`、`internal/pluginkit`、`sdk/debug -> internal/adminapi`；`internal/adminapi -> contracts/debugapi` | Core 与 WebUI 工程模板共用 Admin API 主版本，调试事件的 HTTP 编解码在公开回复上附加平台与账号元数据 |
| `internal/core/packages`、`internal/pluginkit -> internal/releasenotes`；`internal/releasenotes -> contracts/manifest` | 打包和安装预检共用变更日志文件校验，包结构和 SemVer 排序归 manifest |
| `internal/core/router -> internal/core/message/summary` | Router 从本 Core 的设置快照读取文字显示开关并生成单行摘要。摘要只依赖协议与标准库 |
| `internal/core/router -> internal/core/logging` | Core 入站及出站摘要使用 Adapter 来源标签，保留默认 slog 出口 |
| `internal/app`、`internal/core/{router,scheduler,hook,adapter/remote,continuation,tool} -> internal/core/tracing` | Core 装配存储，Mux、Plugin.Call、Core 执行起点和远程平台入口采集步骤；延续与工具确认报告等待阶段。depguard 限定直接引用的位置 |
| `internal/core/tracing -> internal/core/logging`、`internal/core/logging -> internal/inproc` | 从既有文件格式读取日志位置，同进程 SDK 共享已绑定的组件日志出口 |
| `sdk`、`sdk/internal/registry`、`internal/core/{logging,tracing,router,runtime,manage} -> internal/logscope` | Core 在 `Record`、`Go`、不建步的 Mux 分支、运行队列执行入口、菜单 worker 的 `menuOperation.run` 和 `startProfileReload` 启动点登记。延后重载沿用原请求归属，步骤生命周期由原入口管理。SDK 在现有回调入口登记，日志出口读取登记。depguard 按文件限制引用 |
| `internal/core/manage -> internal/core/tracing` | 管理调试操作生成调用标识，查询接口读取独立快照并订阅已提交水位与采集状态 |
| `internal/core/diagnostics -> internal/core/logging` | 读取结构化日志记录，按完整时间、组件身份与级别筛选诊断及最近错误 |
| `internal/core/manage -> internal/core/scheduler` | 列出保留计划中的静态任务（含正常休眠），暂停与恢复复用调度器的持久状态及当前 Activated Session 准入 |
| `internal/core/runtime -> internal/core/adapter/remote` | 绑定当前 Adapter Session，管理实例启停、状态查询及配置诊断 |
| `internal/core/broker -> internal/core/metrics`、`internal/core/pubsub -> internal/core/metrics`、`internal/core/router -> internal/core/metrics`、`internal/app -> internal/core/metrics` | Service、Bus 与事件派发按原因计数，仅在 Core 内存中维护，可通过计数器快照读取 |
| `sdk -> sdk/internal/convert`、`sdk/adapter -> sdk/internal/convert`；`sdk/internal/convert -> contracts`、`-> sdk/message`、`-> sdk/permission`、`-> sdk/errcode` | 集中转换 SDK 自有类型与 pb，并组装 Adapter 的类型化声明；公开 API 使用 SDK 类型 |
| `sdk -> sdk/errcode`、`sdk/message -> sdk/errcode`、`sdk/adapter -> sdk/errcode` | 共用 SDK 错误码与错误类型；`sdk/errcode` 只依赖标准库 |
| `sdk -> sdk/permission`、`-> sdk/event`、`-> sdk/send`、`-> sdk/config`、`-> sdk/internal/rules`；`sdk/rule -> sdk`、`-> sdk/adapter`、`-> sdk/event`、`-> sdk/internal/rules`；`sdk/visible -> sdk`、`-> sdk/permission`、`-> sdk/internal/rules`；`sdk/internal/rules -> contracts/manifest`、`-> sdk/message`、`-> sdk/permission` | 根包共享权限、事件和发送选项的底层身份；Rule 与工具可见性判断的通用逻辑在最小内部包中复用，Adapter 构造及描述仅在创建条件时执行 |
| `sdk/permission ->` 标准库；`sdk/event -> sdk/message`、`-> sdk/internal/convert`、`-> contracts/validate`；`sdk/adapter -> sdk/event`；`sdk/internal/rules -> sdk/message`、`-> sdk/event` | 权限和事件声明独立于根包；标准事件的不可变名称由 event 拥有，订阅与 Adapter 构造共用；SDK 收集阶段仍校验注册与 Handler 签名 |
| `sdk/send -> sdk/internal/registry`、`-> sdk/message` | 独立消息操作传空父调用，Context 方法保留 inbound。 |
| `sdk/internal/registry -> sdk/internal/convert`、`internal/{logscope,payloadschema,wire}`、`sdk/{message,errcode}`、`contracts/{configschema,i18n,message,pb,validate}` | 消息操作与固定服务客户端经当前 Session 调用，按协议校验消息和服务载荷；配置按 Schema 准备与校正，翻译读取 Session 的消息目录。 |
| `sdk`、`sdk/{action,adapter,command,component,config,conversation,gormdb,history,i18n,media,packages,pubsub,render,rpc,task,tool} -> sdk/internal/registry` | 根 SDK 在启动读循环前发布 Session，关闭时撤销默认值。分类包直接读取同一组件的就绪和停止标志、父调用有效期、目录、翻译、能力与 Profile 覆盖；根包准备配置，`sdk/config` 读取同一配置视图并支持子插件延迟读取。 |
| `sdk/packages -> sdk/errcode`、`-> sdk/internal/registry`、`-> contracts/pb`、`-> internal/wire` | 包查询与安装沿固定服务保留父调用及部分结果，管理员判定与安装归 Core |
| `sdk/render -> sdk/errcode`、`-> sdk/internal/registry`、`-> internal/wire`；`internal/core/diagnostics -> internal/core/settings` | SDK 按已就绪 Session 取得渲染设置，直接使用 htmlrender 客户端。诊断归档沿用地址校验，遮盖手工文件中的非法地址和凭据 |
| `sdk -> sdk/rpc`、`-> sdk/button`、`-> sdk/task`、`-> sdk/pubsub`、`-> sdk/tool`、`-> sdk/options`、`-> sdk/web`、`-> sdk/agent/hook`；这些分类包不 import 根 SDK | 分类包定义声明和调用方法。根包按声明登记类型化 Handler、构造 Context 并分派；RPC 流接收按 Session 在 `sdk/internal/registry` 关联 |
| `sdk`、`sdk/button`、`sdk/task`、`sdk/pubsub`、`sdk/rpc -> sdk/internal/declaration`；`sdk/internal/declaration -> contracts/pb` | 根 SDK 与分类包共用声明的底层类型，在登记时读取名称、版本、目标或编码 |
| `sdk/agent`、`sdk/agent/hook`、`sdk/agent/goal`、`sdk/llm -> sdk/rpc` | Agent、钩子、Goal 与模型客户端声明并调用各自的 RPC |
| `sdk/agent -> sdk/media`、`sdk/llm -> sdk/media` | 两个客户端在完整和流式调用前通过 `media.Grant` 授权；`sdk/media` 直接引用 `sdk/errcode`，避免循环依赖根包 |
| `sdk/tool -> sdk/errcode`、`-> sdk/internal/registry` | 工具通过根 SDK 的建造者登记，调用沿内部 registry 复用当前 Session 和父调用 |
| `sdk/adapter -> sdk/web -> sdk/internal/registry`、`sdk -> sdk/internal/registry`、`sdk/web -> internal/wire` | Adapter、插件与子插件通过 `web.RouteBuilder` 绑定 HTTP 处理函数；插件与子插件共享内部登记状态，根 SDK 消费冻结快照并托管 Listener；`web.AdminGrant` 复用内部协议头名 |
| `sdk`、`sdk/adapter -> sdk/internal/adapterhttp`；`sdk/internal/adapterhttp -> sdk/web`、`sdk/internal/registry` | Session 与独立 Bot 共用 Adapter 的登记回调和冻结路由；各自负责鉴权和生命周期。 |
| `sdk/adapter`、`internal/core/manage`、`internal/core/settings -> internal/configenv`；`internal/configenv -> contracts` | Core 与独立 Bot 共用配置环境引用语法、字段声明和列表元素规则，文件校正保留原有的缺失值处理 |
| `sdk/adapter -> contracts/debugapi`、`-> contracts/configschema`、`-> internal/wire` | 独立 Bot 复用调试请求与回执结构，以及保留的内部 HTTP 头名称。账号配置经 `contracts/configschema` 补默认值和校验。运行路径无需根 SDK、Core 或数据库。 |
| `sdk/command -> sdk`、`-> sdk/errcode`、`-> sdk/internal/registry`、`-> sdk/internal/convert`、`-> contracts/pb`、`-> internal/wire` | `command.List` 及菜单 SetMenu/GetMenu/DeleteMenu/MenuStatus/SyncMenu 复用固定服务协议；`sdk/internal/convert` 提供 SDK 与 Adapter 共用的菜单值类型 |
| `sdk/kv -> sdk/sqlitedb`、`sdk/kv -> sdk/errcode` | 复用受管 SQLite 的 Session 连接与 SDK 错误码 |
| `sdk/message -> contracts/message`、`-> contracts/adapterops` | 复用会话、消息句柄与用户字符串的校验规则，并导出契约层定义的会话场景、媒体来源与发送能力名称 |
| `sdk -> sdk/internal/messagecodec`、`sdk/message -> sdk/internal/messagecodec`、`sdk/internal/convert -> sdk/internal/messagecodec` | 共用载荷 Schema 推导和资源注解，转交消息编码错误，避免 message 与 convert 循环依赖 |
| `alonabot-adapter-{telegram,onebot11}/... -> sdk/...`、`-> contracts` | Adapter 通过公共 SDK 与 Core 通信，其中 `sdk/adapter` 定义平台接入接口，`sdk/web` 声明组件 HTTP 路由 |
| `cmd/alonabot -> internal/core/...`、`-> contracts`、`-> internal/tune`、`-> sdk/debug` | 装配；`run` 经 `internal/app` 复用库模式的 Core 装配；`--args` 与 `tune list` 使用调优参数表 |
| `internal/app -> internal/core/...`、`-> contracts`、`-> internal/wire`、`-> internal/tune` | 装配 Core，把已解析的开发描述交给 runtime，将 `*runtime.Runtime` 绑定到管理服务定义的 `manage.Components` 接口 |
| `internal/app`、`internal/development`、`internal/core/runtime`、`sdk/...` -> `internal/inproc` | development 通过 `inproc.Entrypoints[sdk.Plugin]()` 取得启动入口并绑定本次组件，runtime 提供本次 Session 的认证参数与构建资源，app 通过启动参数与 runtime 共享本次测试的 `*inproc.Harness` |
| `internal/core/runtime -> internal/componentresources` | 启动时读取本次资源绑定及 Schema |
| `cmd/alonabot -> internal/generate` | `init`/`check`/`build`/`pack` 复用扫描与资源生成器 |
| `internal/generate -> internal/core/process` | 受管 Go 构建复用进程组／Job 的取消与回收，确认编译后代退出后归还构建锁及临时目录 |
| `internal/pluginkit`、`plugintest -> internal/generate`；`internal/generate`、`internal/pluginkit`、`sdk`、`sdk/component`、`sdk/adapter`、`internal/inproc`、`internal/development`、`plugintest -> internal/componentresources`；仓内相关测试 `-> internal/componentresources`、`-> internal/generate` | CLI 与测试复用扫描和生成；普通构建按入口装配 Metadata 并通过启动参数绑定到 Session；插件与 Adapter 构造时读取工程资源，公开 Metadata 保留独立的类型身份，私有字段由 `componentresources.PrivateMetadata` 持有 |
| `internal/componentresources`、`sdk/adapter -> contracts/manifest`；`internal/componentresources -> contracts/configschema` | 普通构建沿用项目清单校验。Core 和独立 Bot 核对资源清单的角色及平台归属。源码扫描与运行时共用配置翻译检查 |
| `internal/generate`、`sdk/internal/registry -> internal/payloadschema` | 生成器和 SDK 共用 Service、工具载荷 Schema 与任务参数检查，源码扫描留在生成器 |
| `internal/core/adapter/remote` 的测试 `-> internal/inproc` | 自启动的 SDK 协议夹具经内部入口显式交接资源，继续走独立进程的环境与认证流程 |
| `embedded -> internal/core/{runtime,settings}`；`embedded`、`cmd/alonabot -> internal/app`、`-> internal/development`、`-> internal/console`；`internal/console -> internal/app`、`-> internal/development`、`-> internal/core/settings`、`-> sdk/...` | CLI 与建造者共用 Core 和终端 Adapter 装配。嵌入入口只装配宿主挂载所需的公开路由 |
| `internal/development -> internal/core/runtime`、`-> internal/core/{state,host,supervisor,logging,packages}`、`-> internal/{pluginkit,generate,tune}`、`-> sdk/...`、`-> contracts` | 准备开发描述与构建产物，独立进程复用包清单协议检查；离线测试复用临时状态库与 Session 停止流程；热重载通过消费方接口提交操作 |
| `cmd/alonabot -> internal/pluginkit`、`internal/pluginkit -> contracts/...`、`-> internal/generate` | CLI 的 init 和 pack 复用生成器与契约包 |
| `internal/core/manage -> internal/pluginkit`、`-> internal/generate` | 源码安装复用开发 CLI 的打包，并为 go 命令指定下载的工具链与隔离环境 |
| `examples/plugins/... -> sdk/...`、`-> contracts` | 示例只走公共 SDK |
| `scripts/dist -> contracts/release`、`-> internal/core/packages`、`-> internal/core/trust`、`-> internal/tune`、`-> internal/releasenotes`；`scripts/release-notes -> internal/releasenotes`；`internal/releasenotes -> contracts/manifest`；`scripts/release-check -> contracts/manifest`、`-> contracts/release`、`-> internal/core/packages`、`-> internal/core/trust` | 发行构建复用安装预检核对组件身份与资源，发布复验读取包内声明并复用 WebUI 版本检查；两者从 `internal/core/trust` 读取同一份预装清单与官方来源；其余步骤经 `os/exec` 调用 go 与 alonabot |
| `scripts/dist -> contracts/validate`（仅测试代码） | 发行收录夹具声明其链接的协议主版本 |
| `alonabot-webui -> sdk`、`-> sdk/event`、`-> sdk/message`、`-> sdk/sqlitedb`、`-> sdk/web`、`-> contracts/manifest`、`-> contracts/pluginindex` | 官方 WebUI 后台通过公共 SDK 观察事件、发送回执、登记 HTTP 路由，只读写自身受管 SQLite；契约包解析插件源和包内声明，Core 管理数据由浏览器经 Admin API 操作 |
| `examples/devbot -> embedded`、`-> sdk/...` | 库模式示例 |
| `plugintest -> internal/app`、`-> internal/core/runtime.Development`、`-> internal/development`、`-> sdk/...`、`-> internal/inproc`、`-> internal/wire`、`-> contracts`；`examples/plugins/... -> plugintest`（仅测试代码） | 套件以 `development.Component` 附加显式绑定，经 `internal/app` 的嵌入模式装配 Core，并经 `internal/inproc` 接收分发结束通知，并复用 `internal/wire` 的 trace 与媒体分块参数；示例插件的测试使用套件 |
| `alonabot-agent/... -> sdk/...`、`-> contracts` | 官方插件与 Agent 组件通过公共 SDK 接入 Core，并用 `sdk/web` 声明 HTTP 路由；Agent 另用已批准的 MCP go-sdk，`alonabot-agent/provider` 另用 openai-go 与 anthropic-sdk-go |
| `alonabot-plugin-*/...`、`alonabot-agent/... -> alonabot-adapter-<adapter_id>/perm`、`-> alonabot-adapter-<adapter_id>/event`、`-> alonabot-adapter-<adapter_id>/action`、`-> alonabot-adapter-<adapter_id>/segment` | 共享权限、扩展事件、平台动作与扩展格式定义；这些公开包与 Adapter 运行时分离 |
| `alonabot-plugin-*/...`、`alonabot-agent/... -> alonabot-adapter-<adapter_id>`（公开构造） | 显式使用 `rule.FromAdapters` 时允许引用 Adapter 根包的 `New` 构造，只在创建条件时读取注册表的固定平台 ID；使用 `FromAdapterIDs` 时保持无 Adapter 构造依赖。插件只经 SDK 与 Core 通信，账号实例仍由 Core 启停 |
| `alonabot-adapter-<adapter_id>/perm -> sdk/permission`；`alonabot-adapter-<adapter_id>/event -> sdk/event`；`alonabot-adapter-<adapter_id>/action -> sdk/action`、`-> sdk/message`、`-> sdk/errcode`；`alonabot-adapter-<adapter_id>/segment -> sdk/message` | 权限、事件与其类型化定义均由分类包提供；动作通过 `action.Caller` 调用；扩展片段使用消息类型。公开包只依赖标准库及所列 SDK 包 |

明确禁止（重点）：`sdk/internal/*` 不 import `sdk` 根包；`internal/oslock`、`internal/tune`、`internal/clock` 不 import 本 module 任何包；`contracts ->` 任何本 module 包；`internal/wire -> sdk | internal/core`；`sdk -> internal/core | adapters | plugins | agent | cmd`；`sdk` 根包 -> `sdk/rule`、`sdk/visible`、`sdk/media`、`sdk/conversation`、`sdk/action`、`sdk/command`、`sdk/packages`、`sdk/sqlitedb`、`sdk/gormdb`；`internal/core -> sdk | adapters | plugins | agent | cmd`；`adapters -> internal/core`；`plugins | agent -> internal/core | adapters（上表的公开 perm/event/action/segment 包及显式 FromAdapters 构造引用除外）| cmd`；`plugins`、`agent` 之间不互相 import；`internal/development -> internal/app | embedded`；`internal/app` 生产代码和 `internal/core/runtime -> internal/development | internal/pluginkit | sdk`；`internal/core | internal/app | sdk | adapters | plugins | agent -> embedded`；`internal/core | sdk | adapters | embedded -> plugintest`，以及非测试代码 `-> plugintest`；任何包 `-> examples`。依赖图不允许环。

出站格式查询通过当前目标和 `CheckSend` 准入。`send.GetMessageFormats` 独立调用，Context 方法保留可信父调用。`remote` 从实例所属 REGISTER 和能力快照返回描述，SDK 从冻结注册表公布格式、动作与只读预检，`remote` 通过 operations 目录发现预检并绑定原 Session 与代次。标准字段 Schema 与消息工具例子归 `sdk/message.StandardFormats`，平台规则归 Adapter 注册表的支持策略与只读检查；Core 使用 pb 类型，SDK 在公共类型与协议之间转换。`internal/app` 通过 `SetCheckSource` 装配 `media.Store.PrepareSendSource`，以已解析实例对象核对平台文件复用，Store 与发送租约共用来源 Session、期限和完整目标 Grant 授权，预检只读取元数据并保留原来源 token。`send.Options.KeepSegmentIndexes` 在 SendRequest 显式要求原始片段回执；消息服务跟踪 Core 内建修饰来源，并复用 BeforeSend Runner 的逐 Hook 校验回调，在非等值改链时于按钮、媒体及平台副作用前拒绝。普通发送与编辑的 Hook 接收完成渲染和回复修饰的文本，Core 在每份 Hook 回包清除外部 Markdown 标记，再从等值或唯一原文恢复归属；最终格式、来源及扩展检查先于按钮签发和媒体租约。`sdk/tool.RequireConfirmation` 通过追加的协议字段进入现有确认链，deny 优先；`tool.Authorize` 按操作策略决定是否询问。

`contracts/adapterops` 维护标准操作、RPC 名称及从 protobuf 类型生成的 Schema，`contracts/debugapi` 维护管理调用的 JSON 契约；两者供 Core 与 SDK 共用。SDK 按注册表静态实例类型冻结接口能力和具体标准操作资格，命令同步与作用域菜单分别登记，目录、菜单配置和直接 RPC 共用这份资格；`adapter.operations` 通过原 Session 返回目录，remote wrapper 每次查询并复核实例代次。`sdk/debug` 只连接管理 HTTP API；Core 经既有消息服务和 Router 菜单 worker 执行，经上下文传递 trace 与实例绑定。`sdk/debug` 的释放保持 Core 运行。

`manage` 通过 `Components` 查询运行视图、提交候选和生命周期操作、通知在线 Session。runtime 实现接口并负责入队，两个包之间无直接 import。

## 文件组织

模块内部按职责分文件，类型、方法和专属常量就近；独立共享数据契约按主题组织，实现状态仍归自己的所有者。不要求统一 DTO/常量文件或一个类型一个文件。文件内容、注释和拆分标准以 [编码规范](../standards/README.md) 为准；这不改变上面的依赖表。

## 检查

依赖方向由代码审查对照上表把关；import 环由 Go 编译器拒绝。Core 可执行文件与 SDK 根包能链接的第三方模块由审查时用 `go list -deps` 对照[依赖管理](../development/dependency-approval.md)的允许清单核对。

调试事件经管理认证后的 `POST /api/v2/debug/events` 注入运行实例，复用入站身份、平台权限、媒体登记与正常路由，保留真实 Adapter 的接收游标。Router 的短期观察器按来源事件与 trace 汇总实际 Handler 的 Outcomes、调用前参数解析/准入的 Diagnostics 及实际发送回执；调试观察和平台调用在管理元数据写锁及 GC 临界区外等待，各自沿用实例代次、菜单 worker 与 Core 生命周期。真正元数据写入继续串行并按原顺序回收。请求结束或取消即释放观察器，Core 和组件继续运行。`sdk/debug` 对外转换标准 SDK 消息与结果；`plugintest.Connect` 只持有客户端 context。

`sdk/agent/hook` 与 `sdk/agent/goal` 可依赖 `sdk/agent`、`sdk/llm` 和 `sdk/rpc`。Agent Hook 和 Checker 由根 SDK 登记，分类包保留阶段和服务声明。Goal 的记录与调度归 Agent；通用增量关联与身份校验归 Core 通信层，当前能力状态见 [Agent API](../../reference/agent/README.md)。

`contracts/message` 持有共用的原生资源模型、JSON 与 protobuf 转换，SDK 的公开类型保留原名称；`contracts/validate.Definitions` 编译同一 Schema 并按注解交接资源节点。Core 的 `adapter.DefinitionProvider` 返回实例冻结定义；`trustedEvent`、`Invocation` 与 continuation 随附接收快照，remote 单向依赖 router，router 通过 adapter 层的公共抽象读取定义。媒体对象、令牌与回收仍归 media Store。
