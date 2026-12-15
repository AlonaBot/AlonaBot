# 工具目录

本页说明工具的登记、Schema 生成、可见性筛选与策略计算在 SDK 与 Core 之间的分工，面向修改工具目录、工具策略或工具调用链的贡献者。
更新时机：工具登记、可见性规则、策略优先级或锁顺序变化时。

## 登记与策略写入

`p.Tool(name).Description(text).Handle(fn)` 为根插件或子插件登记独立工具，二者共享短名空间，回调保留子插件配置作用域。`internal/generate` 为工具的具名输入输出类型生成 JSON Schema，工具目录与提供方使用同一份输入 Schema。`sdk/tool.List` 通过 `Info.Effect` 返回声明的副作用类别，Agent 将 MCP 注解换算后的类别交给 `sdk/tool.Authorize`。`internal/core/tool` 合并声明、确认记录与策略覆盖；管理层批量写入时先持有 catalog 锁，再按组件 ID 顺序取锁，与安装替换使用同一锁层级。`Catalog.SetPolicy` 将 `state/policy.Tool` 交给 `state.Store.SetToolPolicy`，在同一事务内核对安装记录并保存或删除覆盖。

## 可见性

工具默认延后可见。登记时在 `Handle` 前调用 `Visible()` 可让模型直接看到完整定义，`Visible(check)` 则按本次调用判断。`tool.List` 先筛选访问范围和生效策略，再按在线提供方批量查询条件工具。判断继承父调用的用户和目标，使用提供方生效的 Profile；判断中调用 `tool.List` 返回 `CALL_CYCLE`。缺少父调用、提供方休眠或判断失败时，该批工具保持延后可见。Agent 读取 `Info.AlwaysVisible` 决定是否直接加载定义。

## 策略计算与调用

`Catalog.SetProfile` 从可信父调用取得操作所属配置文件，工具列表、调用、操作策略查询与确认共用策略计算。优先级依次为配置文件的插件开关、非默认配置文件覆盖、全局 `tool_policy` 与声明缺省值。在途工具确认沿用接纳时的策略快照。独立工具通过 Broker 继承父调用权限、Actor、Target、取消与期限，并保留结果与错误。Router 在绑定锁内登记操作同步与确认记录，并一次读取同代次路由与操作供管理查询。工具与 RPC 共用在线及可唤醒路由来源。全局与默认配置文件的工具策略批量写入共用事务、catalog 锁和组件锁顺序。
