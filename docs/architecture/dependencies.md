# 依赖方向与检查

本页列出模块之间允许的 import 边及对应的检查方式，面向新增包、新增跨包 import 或审查依赖改动的贡献者。
更新时机：新增顶层包、改变模块边界或调整允许的依赖边时。

## 依赖方向

`A -> B` 表示 **A 的 Go 源码 import B**（静态依赖，含测试代码），不表示运行时调用或数据流。「模块」指上表每一行的路径前缀；同一模块内部的 import（如 `contracts/release -> contracts/manifest`、`sdk -> sdk/message`）不受限制。跨模块的边只允许下表列出的；标准库和已批准的第三方依赖不受此表限制。

仓库内全部测试与验证入口遵守同一依赖方向，包括独立测试 module、helper、fixture、overlay、构建子命令、CI 和发行、镜像、平台运行验收。禁止反向导入、下载源码、构建或启动上层应用（Agent、WebUI、实际平台 Adapter、业务插件）；这些应用的业务测试归各自仓库。Core、SDK 与协议测试可复用本仓示例或最小协议协作方，只验证本仓契约。整合发行继续收录正式组件资产，资产静态核对保持在发行构建与检查工具中。

| 允许的边 | 理由 |
| --- | --- |
| `internal/core/{router,broker,policy,tool,httpproxy} -> internal/core/permission -> contracts/pb`；`internal/core/auth -> internal/shared/wire` | 共用条件求值与 HTTP 身份头约定 |
| `sdk -> sdk/permission/caller`；`sdk`、`sdk/web`、`sdk/internal/registry -> sdk/permission/request`；`sdk`、`sdk/web`、`sdk/internal/registry -> sdk/internal/expr -> contracts/pb` | SDK 组装声明并在组件内执行请求回调 |
| `internal/core/app -> internal/api/...` | 分别装配 HTTP 路由与插件固定 RPC，其他 Core 包通过消费方定义的接口或函数交互 |
| `internal/api -> internal/api/<业务包>`、`internal/api/... -> internal/api/internal/{request,response}` | 根入口注册 HTTP 路由，业务包独立注册插件 RPC，共用请求类型绑定与错误映射，各业务入口之间无直接依赖 |
| `internal/api/... -> internal/core/...`（除 `app`）、`-> internal/shared/{componentresources,concurrent,configenv,httpapi,tune,wire}`、`-> contracts/...` | 调用组件、配置、任务等业务操作并转换管理载荷。追踪依赖受下表和 depguard 限制 |
| `internal/core/{component,config/apply,message,policy,profile/edit,router,tasks,tool/policies} -> internal/shared/concurrent` | 锁与状态由所属业务对象持有，按键互斥的调用方共享同一实例 |
| `internal/core/{app,httpproxy,profile/edit}`、`internal/api`、`internal/api/{configuration,packages}`、`internal/cli/admin/... -> internal/core/auth` | 共用管理员凭据与会话，页面代理和 Profile 编辑器共享请求期授权表 |
| `internal/core/scheduler`、`internal/core/continuation`、`internal/core/app`、`plugintest -> internal/shared/clock` | 同一时钟拥有调度与等待的 Now 和定时器；生产装配真实时钟，测试装配手动时钟 |
| `internal/core/state/component`、`internal/core/logging`、`internal/core/telemetry`、`internal/core/diagnostics`、`internal/core/build/pluginkit`、`scripts/release-check -> contracts/manifest` | 角色类型及常量共用单一定义，日志标签按角色拼写推导 |
| `internal/core/state/chat`、`internal/core/router`、`sdk/command/menu`、`sdk/internal/convert -> contracts/command`；`internal/core/router`、`contracts/validate`、`sdk/message -> contracts/message` | 命令菜单模式、位置类别、命令执行结果与原生消息资源在契约层定义，数据库和协议边界保留字符串值 |
| `internal/shared/wire -> contracts` | 帧内承载生成的 Envelope 类型 |
| `sdk/adapter`、`internal/core/adapter/remote -> internal/shared/wire` | 独立 Bot 与 Core 共用 Adapter 标准事件的类型与载荷匹配规则。 |
| `internal/shared/wire -> internal/shared/tune`、`sdk/... -> internal/shared/tune`、`internal/core/... -> internal/shared/tune` | 读取调优参数的生效值 |
| `sdk/... -> contracts`、`sdk/... -> internal/shared/wire`、`sdk/... -> internal/shared/oslock` | SDK 复用协议实现和独占文件锁，分别锁定组件的 `runtime.lock` 和独立 Bot 的游标。 |
| `internal/core/... -> contracts`、`internal/core/... -> internal/shared/wire`、`internal/core/... -> internal/shared/oslock` | Core 侧协议、core.lock 与停机复制时临时持有 runtime.lock |
| `internal/core/app`、`internal/core/{profile/edit,router,component/slots,tool,tool/policies} -> internal/core/profile`；`internal/core/profile -> internal/core/state`、`-> internal/core/settings`、`-> contracts/configschema`、`-> internal/shared/wire` | app 将 `profile.Reader` 传给 router、component/slots 和 tool。管理 API 与固定服务建立配置文件快照，Router 复用准入和过滤的操作视图，运行槽读取覆盖并通知在线 Session，工具目录、调用与操作确认读取同次策略操作的覆盖及插件开关。Profile 通过回调读取 Schema，依赖状态库、Core 设置与协议契约 |
| `internal/core/{message,scheduler,component/slots,config/apply,profile/edit} -> internal/core/router` | 消息发送与编辑只消费目标准入和回复观察，调度与配置更新核对原 Session |
| `internal/core/idle -> internal/core/settings`、`-> internal/core/supervisor`、`-> internal/core/state/component`、`-> contracts/manifest`、`-> contracts/pb/alonabotv1`、`-> internal/shared/tune`；`internal/api/packages`、`internal/core/component/slots -> internal/core/idle` | 装配和管理策略读取、活动与运行状态快照、调优值 |
| `internal/core/buttons -> internal/core/router` | 复用可信 Caller；message 与 router 通过函数注入接入 buttons |
| `internal/core/{broker,policy,tool} -> internal/core/router` | Service、命令策略、工具与 Router 派发共用权限匹配，访问顺序和拒绝结果由各调用方保留 |
| `internal/core/state -> internal/core/state/{database,migration}`；`internal/core/state/migration -> internal/core/state/database` | 状态库入口按顺序取得目录锁、打开连接、执行迁移并核对文件权限。迁移复用数据库事务，持有独立的历史表模型 |
| `internal/core/state -> internal/core/state/{admin,button,chat,component,conversation,policy,profile,schedule}`；各业务子包 `-> internal/core/state/database` | 在状态库内部，各业务子包只依赖 database，彼此不导入。database 与 migration 均不导入业务子包 |
| `internal/core/auth -> internal/core/state/admin`；`internal/core/buttons -> internal/core/state/button`；`internal/core/conversation -> internal/core/state/conversation`；`internal/core/{adapter/remote,options} -> internal/core/state/chat` | 装配时传入对应的业务 Store，选项来源复用聊天查询的类型和读取函数 |
| `internal/core/{profile,router} -> internal/core/state/chat`、`internal/core/profile -> internal/core/state/profile`、`internal/core/{policy,tool,tool/policies} -> internal/core/state/policy`、`internal/core/scheduler -> internal/core/state/schedule`、`internal/core/policy -> internal/core/profile` | 跨域读取经状态库对应子包进行 |
| Core、CLI、端到端测试与场景模板 `-> internal/core/state/component` | 仅使用组件表的模块直接接收 `*component.Store`，装配传入 `store.Component`。跨子包调用方接收根 Store |
| `internal/core/state/component` 的外部集成测试 `-> internal/core/state` | 测试通过正式入口打开真实状态库，再访问组件 Store |
| Core、CLI 与端到端测试 `-> internal/core/state/database`；`internal/core/diagnostics -> internal/core/state/migration` | 调用方匹配共用错误。离线诊断复用状态文件名与引入配置修订的版本号 |
| `tests/e2e -> internal/core/state/policy` | 卸载测试写入并回读命令策略，验证仅清理数据时保留策略，完全清理时将其纳入清理预览 |
| `internal/core/state/database`、`internal/core/settings`、`internal/core/journal -> internal/core/logging` | 共用 Core 的 CRITICAL 级别记录状态库、设置与提交后故障；SDK 独立定义 `sdk.LevelCritical`，两侧共用协议的 `LogLevel` |
| `internal/core/gc`、`internal/core/{component,component/catalog}`、`internal/core/supervisor -> internal/core/candidate`；`internal/core/candidate`、`internal/core/gc -> internal/core/config` | 数据库路径由候选资源包定义，配置快照文件名由配置包定义 |
| `internal/core/journal`、`internal/core/gc`、`internal/core/{component,component/catalog,component/launch,component/slots,build,build/pluginkit,config/apply,selfupdate,app} -> internal/core/packages` | 共用不可变程序包目录的命名规则；安装包预检与已登记组件的启动和回退共用协议检查 |
| `internal/core/app`、`internal/cli/...`、`sdk/debug -> internal/shared/httpapi` | 共享 HTTP 路径和实例创建请求。路径版本与 `core/packages.AdminAPIMajor` 分别演进 |
| `internal/core/router`、`sdk/debug -> internal/shared/debugevent -> contracts/debugapi` | 调试回复保留平台与账号身份，供 SDK 还原消息链 |
| `internal/cli/... -> internal/core/{component,packages,lifecycle}`、`internal/core/selfupdate -> internal/core/lifecycle` | CLI 复用安装输入、卸载范围和更新进度，自更新器向生命周期门禁发布状态 |
| `internal/core/policy -> internal/core/component/catalog`、`-> internal/core/settings` | 更新实例许可和批量提交命令策略前，在组件锁内核对安装记录，批量提交另持目录锁；实例名沿用设置文件的校验规则 |
| `internal/core/{router,adapter/remote,app,component/slots} -> internal/core/component/session` | 连接身份由 Session 持有，宿主注册与分流共用 Adapter 私有服务清单 |
| `internal/core/router -> internal/core/adapter`、`internal/core/app -> internal/core/adapter/remote` | Router 按账号查询接口取用实例，宿主将事件接纳与菜单同步分别注入远程进程。Adapter 各实现不依赖 Router |
| `internal/core/packages`、`internal/core/build/pluginkit -> internal/shared/releasenotes`；`internal/shared/releasenotes -> contracts/manifest` | 打包和安装预检共用变更日志文件校验，包结构和 SemVer 排序归 manifest |
| `internal/core/{router,adapter/remote} -> internal/core/message/summary` | 远程实例记录账号身份和连接状态。Router 从本 Core 的设置快照读取文字显示开关并生成单行摘要。摘要只依赖协议与标准库 |
| `internal/core/{router,adapter/remote} -> internal/core/logging` | 远程实例记录账号身份和连接状态。Core 入站及出站摘要使用 Adapter 来源标签，保留默认 slog 出口 |
| `internal/core/app`、`internal/core/{agenttask,broker,diagnostics,router,state,tool,tracing,usage}`、`alonabot-agent -> contracts/execution` | 官方 Agent 使用固定 JSON RPC；Core 识别目标、按 Session 授权、过滤正文并分库存储。`internal/core/app`、`internal/core/{agenttask,config/apply,github,render,tool} -> internal/core/diagnostics` 复用文本脱敏。 |
| `internal/core/app`、`internal/core/{router,scheduler,hook,adapter/remote,continuation,tool} -> internal/core/tracing` | Core 装配存储，Mux、Plugin.Call、Core 执行起点和远程平台入口采集步骤；延续与工具确认报告等待阶段。depguard 限定直接引用的位置 |
| `internal/core/tracing -> internal/core/logging`、`internal/core/logging -> internal/shared/inproc` | 从既有文件格式读取日志位置，同进程 SDK 共享已绑定的组件日志出口 |
| `sdk/internal/session`、`sdk/internal/registry`、`internal/core/{logging,tracing,router,component/slots,profile/edit} -> internal/shared/logscope` | Core 在 `Record`、`Go`、不建步的 Mux 分支、运行队列执行入口、菜单 worker 的 `menuOperation.run` 和 `startProfileReload` 启动点登记。延后重载沿用原请求归属，步骤生命周期由原入口管理。SDK 在现有回调入口登记，日志出口读取登记。depguard 按文件限制引用 |
| `internal/api/packages -> internal/shared/componentresources`、`-> internal/core/webhost`、`-> contracts/i18n` | 管理页面复用静态文件检查、沙箱 CSP 和标题翻译 |
| `internal/api/{debug,logs,live} -> internal/core/tracing` | 管理调试操作生成调用标识，查询接口读取独立快照并订阅已提交水位与采集状态 |
| `internal/core/diagnostics -> internal/core/logging` | 读取结构化日志记录，按完整时间、组件身份与级别筛选诊断及最近错误 |
| `internal/api/jobs -> internal/core/scheduler` | 列出保留计划中的静态任务（含正常休眠），暂停与恢复复用调度器的持久状态及当前 Activated Session 准入 |
| `internal/core/component/slots -> internal/core/adapter/remote` | 绑定当前 Adapter Session，管理实例启停、状态查询及配置诊断 |
| `internal/core/broker -> internal/core/metrics`、`internal/core/pubsub -> internal/core/metrics`、`internal/core/router -> internal/core/metrics`、`internal/core/app -> internal/core/metrics` | Service、Bus 与事件派发按原因计数，仅在 Core 内存中维护，可通过计数器快照读取 |
| `sdk/adapter -> sdk`；`sdk`、`sdk/adapter`、`sdk/internal/adapterruntime -> sdk/internal/adapterhost`、`sdk/internal/adapteremit`；`sdk -> sdk/internal/{session,adapterruntime,cmdargs}`；`sdk/internal/adapterruntime -> sdk/internal/session` | `adapter.Run` 经 `internal/shared/inproc` 启动独立组件；宿主和公开入口共用同一实例接口及游标选项，共享连接/会话引擎与 Adapter 运行时下沉至内部包，根包不反向依赖 `sdk/adapter`。 |
| `sdk/action -> sdk/adapter`、`sdk/permission`、`sdk/tool`、`sdk/internal/{convert,registry,platform}`；`sdk/adapter/format -> sdk/internal/{platform,convert,messagecodec}`、`-> contracts/message`、`-> sdk/message`、`-> sdk/errcode`；`sdk/media`、`sdk/adapter -> sdk/internal/mediareader` | 动作统一限定名和类型绑定，扩展格式共用命名规则，插件与实例按各自授权通道分块读取。 |
| `sdk -> sdk/internal/convert`、`sdk/adapter -> sdk/internal/convert`；`sdk/internal/convert -> contracts`、`-> sdk/internal/expr`、`-> sdk/message`、`-> sdk/permission`、`-> sdk/errcode` | 集中转换 SDK 自有类型与 pb，并组装 Adapter 的类型化声明；公开 API 使用 SDK 类型 |
| `sdk -> sdk/errcode`、`sdk/message -> sdk/errcode`、`sdk/adapter -> sdk/errcode` | 共用 SDK 错误码与错误类型；`sdk/errcode` 只依赖标准库 |
| `sdk -> sdk/permission`、`-> sdk/event`、`-> sdk/send`、`-> sdk/config`、`-> sdk/internal/rules`；`sdk/rule -> sdk`、`-> sdk/adapter`、`-> sdk/event`、`-> sdk/internal/rules`；`sdk/visible -> sdk`、`-> sdk/permission`、`-> sdk/internal/rules`；`sdk/internal/rules -> contracts/manifest`、`-> sdk/message`、`-> sdk/permission` | 根包共享权限、事件和发送选项的底层身份；Rule 与工具可见性判断的通用逻辑在最小内部包中复用，Adapter 构造及描述仅在创建条件时执行 |
| `sdk/permission`、`sdk/permission/{caller,request} -> sdk/internal/expr`、`-> contracts/pb`；`sdk/event -> sdk/message`、`-> sdk/internal/convert`、`-> contracts/validate`；`sdk/adapter -> sdk/event`；`sdk/internal/rules -> sdk/message`、`-> sdk/event` | 权限和事件声明独立于根包；标准事件的不可变名称由 event 拥有，订阅与 Adapter 构造共用；SDK 收集阶段仍校验注册与 Handler 签名 |
| `sdk/send -> sdk/internal/registry`、`-> sdk/message` | 独立消息操作传空父调用，Context 方法保留 inbound。 |
| `sdk/internal/registry -> sdk/internal/convert`、`internal/shared/{logscope,payloadschema,wire}`、`sdk/{message,errcode}`、`contracts/{configschema,i18n,message,pb,validate}` | 消息操作与固定服务客户端经当前 Session 调用，按协议校验消息和服务载荷；配置按 Schema 准备与校正，翻译读取 Session 的消息目录。 |
| `sdk`、`sdk/{action,adapter,command,component,config,conversation,gormdb,i18n,media,packages,pubsub,render,rpc,task,tool} -> sdk/internal/registry` | 根 SDK 在启动读循环前发布 Session，关闭时撤销默认值。分类包直接读取同一组件的就绪和停止标志、父调用有效期、目录、翻译、能力与 Profile 覆盖；根包准备配置，`sdk/config` 读取同一配置视图并支持子插件延迟读取。 |
| `sdk/packages -> sdk/errcode`、`-> sdk/internal/registry`、`-> contracts/pb`、`-> internal/shared/wire` | 包查询、安装与更新沿固定服务保留父调用及部分结果，管理员判定、安装与更新归 Core |
| `sdk/render -> sdk/errcode`、`-> sdk/internal/registry`、`-> internal/shared/wire`；`internal/core/diagnostics -> internal/core/settings` | SDK 按已就绪 Session 取得渲染设置，直接使用 htmlrender 客户端。诊断归档沿用地址校验，遮盖手工文件中的非法地址和凭据 |
| `sdk -> sdk/rpc`、`-> sdk/button`、`-> sdk/task`、`-> sdk/pubsub`、`-> sdk/tool`、`-> sdk/options`、`-> sdk/web`、`-> sdk/agent/hook`、`-> sdk/agent/hook/compact`；这些分类包不 import 根 SDK | 分类包定义声明、载荷和调用方法。根包按声明登记类型化 Handler、构造 Context 并分派；RPC 流接收按 Session 在 `sdk/internal/registry` 关联 |
| `sdk`、`sdk/button`、`sdk/task`、`sdk/pubsub`、`sdk/rpc -> sdk/internal/declaration`；`sdk/internal/declaration -> contracts/pb` | 根 SDK 与分类包共用声明的底层类型，在登记时读取名称、版本、目标或编码 |
| `sdk/agent`、`sdk/agent/turn`、`sdk/ai/{llm,embed,speech,rerank,decide} -> sdk/rpc` | Agent、主动对话与模型客户端声明并调用各自的 RPC；`sdk/agent/hook` 与 `sdk/agent/hook/compact` 只声明载荷与补丁类型 |
| `sdk/ai/{llm,embed,speech,rerank,decide}`、`sdk/agent -> sdk/ai`；`sdk/agent -> sdk/ai/llm`；`sdk/agent`、`sdk/agent/turn`、`sdk/ai/llm -> sdk/errcode`；`sdk/agent/turn -> sdk/message` | 模型客户端共享 Agent 目标和媒体引用，工具循环复用生成请求，主动对话接收消息链 |
| `sdk/agent`、`sdk/agent/turn`、`sdk/ai/{llm,speech} -> sdk/media` | 客户端在传递媒体前通过 `media.Grant` 授权；`sdk/media` 直接引用 `sdk/errcode`，避免循环依赖根包 |
| `sdk/tool -> sdk/errcode`、`-> sdk/message`、`-> sdk/internal/convert`、`-> sdk/internal/registry` | 工具通过根 SDK 的建造者登记，调用沿内部 registry 复用当前 Session 和父调用，并返回调用期间的发送回执 |
| `sdk/adapter -> sdk/web -> sdk/internal/registry`、`sdk -> sdk/internal/registry`、`sdk/web -> internal/shared/wire` | Adapter、插件与子插件通过 `web.RouteBuilder` 绑定 HTTP 处理函数；插件与子插件共享内部登记状态，根 SDK 消费冻结快照并托管 Listener；`web.AdminGrant` 复用内部协议头名 |
| `sdk`、`sdk/adapter -> sdk/internal/adapterhttp`；`sdk/internal/adapterhttp -> sdk/web`、`sdk/internal/registry` | Session 与独立 Bot 共用 Adapter 的登记回调和冻结路由；各自负责鉴权和生命周期。 |
| `sdk/adapter`、`internal/core/component/instances`、`internal/core/settings -> internal/shared/configenv`；`internal/shared/configenv -> contracts` | Core 与独立 Bot 共用配置环境引用语法、字段声明和列表元素规则，文件校正保留原有的缺失值处理 |
| `sdk/adapter -> contracts/debugapi`、`-> contracts/configschema`、`-> sdk/config`、`-> internal/shared/wire` | 独立 Bot 复用调试请求与回执结构，以及保留的内部 HTTP 头名称。账号配置经 `contracts/configschema` 补默认值和校验，托管实例与独立 Bot 均通过 `sdk/config` 读取。独立 Bot 不启动 Core，也不要求数据库。 |
| `sdk/command`、`sdk/command/menu -> sdk/internal/registry`、`-> contracts/pb`、`-> internal/shared/wire`；`sdk/command -> sdk/errcode`；`sdk/command/menu -> sdk/internal/{adapterhost,convert}`；`sdk/adapter -> sdk/command/menu`、`-> sdk/adapter/format` | `command.List` 查询命令目录，`menu.Set`、`Get`、`Delete`、`Status`、`Sync` 操作平台菜单。 |
| `sdk -> sdk/platform`；`sdk`、`sdk/platform -> sdk/internal/platformclient`；`sdk/internal/platformclient -> sdk/internal/registry`、`-> sdk/errcode`、`-> internal/shared/wire`；`sdk/platform -> sdk/internal/{adapterhost,convert,registry}`、`-> sdk/errcode`、`-> sdk/message`、`-> sdk/permission`、`-> sdk/tool`、`-> contracts/pb`、`-> internal/shared/wire` | 根包传入回调状态，平台目录与动作调用共享已选实例。 |
| `sdk/kv -> sdk/sqlitedb`、`sdk/kv -> sdk/errcode` | 复用受管 SQLite 的 Session 连接与 SDK 错误码 |
| `sdk/message -> contracts/message`、`-> contracts/adapterops` | 复用会话、消息句柄与用户字符串的校验规则，并导出契约层定义的会话场景、媒体来源与发送能力名称 |
| `sdk -> sdk/internal/messagecodec`、`sdk/message -> sdk/internal/messagecodec`、`sdk/internal/convert -> sdk/internal/messagecodec` | 共用载荷 Schema 推导和资源注解，转交消息编码错误，避免 message 与 convert 循环依赖 |
| `alonabot-adapter-{telegram,onebot11}/... -> sdk/...`、`-> contracts` | Adapter 通过公共 SDK 与 Core 通信，其中 `sdk/adapter` 定义平台接入接口，`sdk/web` 声明组件 HTTP 路由 |
| `cmd/alonabot -> internal/cli`；`internal/cli -> internal/core/...`、`-> contracts`、`-> internal/shared/tune`、`-> sdk/debug`、`-> sdk/message` | 入口分离：`cmd/alonabot` 只注入构建版本并转交 `internal/cli`；`internal/cli` 逐级装配命令树、管理 HTTP 客户端、`run` 与 `tune list` |
| `internal/core/app -> internal/core/...`、`-> contracts`、`-> internal/shared/...` | 装配 Core，按调用方需要注入组件清单、运行队列、实例控制或 Session 操作 |
| `internal/core/app`、`internal/cli/development`、`internal/core/component/{slots,launch}`、`sdk/...` -> `internal/shared/inproc` | development 通过 `inproc.Entrypoints[sdk.Plugin]()` 取得启动入口并绑定本次组件，运行槽提供本次 Session 的认证参数与构建资源，app 通过启动参数与运行槽共享本次测试的 `*inproc.Harness` |
| `internal/core/component/{slots,launch} -> internal/shared/componentresources` | 启动时读取本次资源绑定及 Schema |
| `internal/cli -> internal/core/build/generate` | `init`/`check`/`build`/`pack` 复用扫描与资源生成器 |
| `internal/core/build/generate -> internal/core/process` | 受管 Go 构建复用进程组／Job 的取消与回收，确认编译后代退出后归还构建锁及临时目录 |
| `internal/core/build/pluginkit`、`plugintest -> internal/core/build/generate`；`internal/core/build/generate`、`internal/core/build/pluginkit`、`sdk`、`sdk/component`、`sdk/adapter`、`internal/shared/inproc`、`internal/cli/development`、`plugintest -> internal/shared/componentresources`；仓内相关测试 `-> internal/shared/componentresources`、`-> internal/core/build/generate` | CLI 与测试复用扫描和生成；普通构建按入口装配 Metadata 并通过启动参数绑定到 Session；插件与 Adapter 构造时读取工程资源，公开 Metadata 保留独立的类型身份，私有字段由 `componentresources.PrivateMetadata` 持有 |
| `internal/shared/componentresources`、`sdk/adapter -> contracts/manifest`；`internal/shared/componentresources -> contracts/configschema` | 普通构建沿用项目清单校验。Core 和独立 Bot 核对资源清单的角色及平台归属。源码扫描与运行时共用配置翻译检查 |
| `internal/core/build/generate`、`sdk/internal/registry -> internal/shared/payloadschema` | 生成器和 SDK 共用 Service、工具载荷 Schema 与任务参数检查，源码扫描留在生成器 |
| `internal/core/adapter/remote` 的测试 `-> internal/shared/inproc` | 自启动的 SDK 协议夹具经内部入口显式交接资源，继续走独立进程的环境与认证流程 |
| `embedded -> internal/core/{component/launch,settings}`；`embedded`、`internal/cli -> internal/core/app`、`-> internal/cli/development`、`-> internal/cli/console`；`internal/cli/console -> internal/core/app`、`-> internal/cli/development`、`-> internal/core/{settings,logging}`、`-> sdk/...` | CLI 与建造者共用 Core 和终端控制台装配。嵌入入口只装配宿主挂载所需的公开路由 |
| `internal/cli/development -> internal/core/component/launch`、`-> internal/core/{state,host,supervisor,logging,packages}`、`-> internal/core/build/{pluginkit,generate}`、`-> internal/shared/tune`、`-> sdk/...`、`-> contracts` | 准备开发描述与构建产物，独立进程复用包清单协议检查；离线测试复用临时状态库与 Session 停止流程；热重载通过消费方接口提交操作 |
| `internal/cli -> internal/core/build/pluginkit`、`internal/core/build/pluginkit -> contracts/...`、`-> internal/core/build/generate` | CLI 的 init 和 pack 复用生成器与契约包 |
| `internal/core/build -> internal/core/build/pluginkit`、`-> internal/core/build/generate` | 源码安装复用开发 CLI 的打包，并为 go 命令指定本机或下载的工具链与隔离环境 |
| `examples/plugins/... -> sdk/...`、`-> contracts` | 示例只走公共 SDK |
| `scripts/dist -> contracts/release`、`-> internal/core/packages`、`-> internal/core/trust`、`-> internal/shared/tune`、`-> internal/shared/releasenotes`；`scripts/release-notes -> internal/shared/releasenotes`；`internal/shared/releasenotes -> contracts/manifest`；`scripts/release-check -> contracts/manifest`、`-> contracts/release`、`-> internal/core/packages`、`-> internal/core/trust` | 发行构建复用安装预检核对组件身份与资源，发布复验读取包内声明并复用 WebUI 版本检查；两者从 `internal/core/trust` 读取同一份预装清单与官方来源；其余步骤经 `os/exec` 调用 go 与 alonabot |
| `scripts/dist -> contracts/validate`（仅测试代码） | 发行收录夹具声明其链接的协议主版本 |
| `alonabot-webui -> sdk`、`-> sdk/event`、`-> sdk/message`、`-> sdk/sqlitedb`、`-> sdk/web`、`-> contracts/manifest` | 官方 WebUI 后台通过公共 SDK 观察事件、发送回执、登记 HTTP 路由，只读写自身受管 SQLite；契约包解析包内声明，Core 管理数据由浏览器经 Admin API 操作 |
| `examples/devbot -> embedded`、`-> sdk/...` | 库模式示例 |
| `plugintest -> internal/core/app`、`-> internal/core/component/launch.Development`、`-> internal/cli/development`、`-> sdk/...`、`-> internal/shared/inproc`、`-> internal/shared/wire`、`-> contracts`；`examples/plugins/... -> plugintest`（仅测试代码） | 套件以 `development.Component` 附加显式绑定，经 `internal/core/app` 的嵌入模式装配 Core，并经 `internal/shared/inproc` 接收分发结束通知，并复用 `internal/shared/wire` 的 trace 与媒体分块参数；示例插件的测试使用套件 |
| `alonabot-agent/... -> sdk/...`、`-> contracts` | 官方插件与 Agent 组件通过公共 SDK 接入 Core，并用 `sdk/web` 声明 HTTP 路由；Agent 另用已批准的 MCP go-sdk，`alonabot-agent/provider` 另用 openai-go 与 anthropic-sdk-go |
| `alonabot-plugin-*/...`、`alonabot-agent/... -> alonabot-adapter-<adapter_id>/perm`、`-> alonabot-adapter-<adapter_id>/event`、`-> alonabot-adapter-<adapter_id>/{action,client}`、`-> alonabot-adapter-<adapter_id>/segment` | 共享权限、扩展事件、平台动作与扩展格式定义；这些公开包与 Adapter 运行时分离 |
| `alonabot-adapter-<adapter_id>/perm -> sdk/permission`；`alonabot-adapter-<adapter_id>/event -> sdk/event`；`alonabot-adapter-<adapter_id>/{action,client} -> sdk/action`、`-> sdk/adapter`、`-> sdk/permission`、`-> sdk/message`、`-> sdk/errcode`；`alonabot-adapter-<adapter_id>/segment -> sdk/message`、`-> sdk/adapter/format` | 权限、事件与其类型化定义均由分类包提供；动作通过 `adapter.Caller` 调用；扩展片段使用消息类型。公开包只依赖标准库及所列 SDK 包 |

`sdk/agent/hook` 可依赖 `sdk/agent` 与 `sdk/ai/llm`，`sdk/agent/hook/compact` 依赖 `sdk/agent/hook`，`sdk/agent/turn` 依赖 `sdk/agent` 与 `sdk/ai`。见[模块与职责](modules.md#agent-hook-与主动对话)。

`internal/shared` 只依赖共享包、契约、标准库及已批准的第三方包。`internal/core/app` 是 Core 中唯一可引入 `internal/api` 的包。SDK 只引用 `internal/shared` 下的内部能力。

明确禁止（重点）：`sdk/internal/*` 不 import `sdk` 根包；`internal/shared/oslock`、`internal/shared/tune`、`internal/shared/clock` 不 import 本 module 任何包；`contracts ->` 任何本 module 包；`internal/shared/wire -> sdk | internal/core`；`sdk -> internal/core | adapters | plugins | agent | cmd`；`sdk` 根包 -> `sdk/rule`、`sdk/visible`、`sdk/media`、`sdk/conversation`、`sdk/action`、`sdk/command`、`sdk/packages`、`sdk/sqlitedb`、`sdk/gormdb`；`internal/core -> sdk | adapters | plugins | agent | cmd`；`adapters -> internal/core`；`plugins | agent -> internal/core | adapters（上表的公开 perm/event/action/segment 包除外）| cmd`；`plugins`、`agent` 之间不互相 import；`internal/cli/development -> internal/core/app | embedded`；`internal/core/app` 生产代码和 `internal/core/component/slots -> internal/cli/development | internal/core/build/pluginkit | sdk`；`internal/core | internal/core/app | sdk | adapters | plugins | agent -> embedded`；`internal/core | sdk | adapters | embedded -> plugintest`，以及非测试代码 `-> plugintest`；任何包 `-> examples`。依赖图不允许环。

`component`、`config/apply` 和 `profile/edit` 各自声明使用的操作接口。`component/slots` 实现这些操作，由 `app` 绑定。只读查询使用 `Registry`，接纳变更使用 `Queue`，运行槽的退出与停机由 `Controller` 裁决。

## 检查

依赖方向由代码审查对照上表把关；import 环由 Go 编译器拒绝。Core 可执行文件与 SDK 根包能链接的第三方模块由审查时用 `go list -deps` 对照[依赖管理](../development/dependency-approval.md)的允许清单核对。
