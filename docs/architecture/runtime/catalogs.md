# 命令菜单与工具目录

本页说明 Core 维护的两份目录：平台命令菜单在 Router、实例 worker、状态库与 Adapter 之间的同步分工，以及工具的登记、Schema 生成、可见性筛选与策略计算在 SDK 与 Core 之间的分工，面向修改命令菜单同步、工具目录、工具策略或工具调用链的贡献者。
更新时机：菜单触发来源、worker 职责或菜单状态保存方式变化时；工具登记、可见性规则、策略优先级或锁顺序变化时。

## 命令菜单同步

命令菜单按仅拥有 `user` 的普通用户求值生效条件。工具目录保留调用方限制，将用户叶子视为可能满足，执行时再按可信身份检查完整条件。菜单协议见[命令菜单](../../reference/protocol/builtin-services.md#命令菜单)。

### 刷新触发

`app` 分别为远程 Adapter 绑定事件入口 `adapter.Sink` 和菜单入口 `remote.CommandMenus`。实例上线和离线时，Adapter 在状态锁外按登记身份通知 Router 启停菜单同步。旧实例迟到的停止通知只取消原任务。Router 在 `Attach`、`Detach` 时安排菜单刷新，命令策略变化通过 `CommandsChanged` 触发刷新。调试入口通过 Router 选定实例并注入事件或执行菜单请求；消息服务通过同一个 Router 记录发送与编辑回执，调度服务通过它核对调用方 Session。

### 实例 worker 与状态

命令菜单由 `internal/core/router/command_menu*.go` 的实例 worker 串行拥有，负责自动计算、模式切换、手动写入、owner 回收和定向就绪事件。`state/chat` 按 Adapter+account 保存模式、聊天关系和位置，事件游标与关系同事务提交；远端每项成功后立即记账。`remote` 只转发类型化配置和操作，SDK 的实例执行锁跨菜单调用与停止排空，Adapter 只承担平台 Set/Get/Delete。

## 工具目录

### 登记与策略写入

`p.Tool(name).Description(text).Handle(fn)` 为根插件或子插件登记独立工具，二者共享短名空间，回调保留子插件配置作用域。`internal/core/build/generate` 为工具的具名输入输出类型生成 JSON Schema，工具目录与提供方使用同一份输入 Schema。`sdk/tool.List` 通过 `Info.Effect` 返回声明的副作用类别，Agent 将 MCP 注解换算后的类别交给 `sdk/tool.Authorize`。`internal/core/tool` 合并声明、确认记录与策略覆盖；管理层批量写入时先持有 catalog 锁，再按组件 ID 顺序取锁，与安装替换使用同一锁层级。`Catalog.SetPolicy` 将 `state/policy.Tool` 交给 `state.Store.SetToolPolicy`，在同一事务内核对安装记录并保存或删除覆盖。

### 工具参数定义

`internal/core/build/generate` 和 SDK 运行时反射共用 `internal/shared/payloadschema`。它将 `jsonschema` 原文写入字段的 `description`，按逗号拆分 `enum` 并去掉每项首尾空白，再按字段类型和目标位宽解析字符串、整数、浮点数或布尔值。空项、类型不符或越界会在生成时报字段诊断，普通 Go 构建则在登记时报错。相同规则适用于共用推导器的工具输出和 Service 载荷。

SDK 将输入 Schema 写入 `ToolSpec.InputSchemaJson`，Core 经 `tool.List` 将它交给 Agent。Core 和 SDK 都在调用前校验参数。输入 Schema 随完整路由参与同一代次的快照比对。已发布插件重新构建后按正常升级流程安装，新候选代次保存自己的快照。直接替换原代次的程序会触发构建或路由摘要不匹配。

### 可见性

工具默认延后可见。登记时在 `Handle` 前调用 `Visible()` 可让模型直接看到完整定义，`Visible(check)` 则按本次调用判断。`tool.List` 先筛选访问范围和生效策略，再按在线提供方批量查询条件工具。判断继承父调用的用户和目标，使用提供方生效的 Profile；判断中调用 `tool.List` 返回 `CALL_CYCLE`。缺少父调用、提供方休眠或判断失败时，该批工具保持延后可见。Agent 读取 `Info.AlwaysVisible` 决定是否直接加载定义。

### 策略计算与调用

`Catalog` 从可信父调用取得操作所属配置文件，没有父调用时使用默认配置文件，工具列表、调用、操作策略查询与确认共用策略计算。优先级依次为配置文件的插件开关、非默认配置文件覆盖、全局 `tool_policy` 与声明缺省值。在途工具确认沿用接纳时的策略快照。独立工具通过 Broker 继承父调用权限、Actor、Target、取消与期限，并保留结果与错误。Router 在绑定锁内登记操作同步与确认记录，并一次读取同代次路由与操作供管理查询。工具与 RPC 共用在线及可唤醒路由来源。全局与默认配置文件的工具策略批量写入共用事务、catalog 锁和组件锁顺序。
