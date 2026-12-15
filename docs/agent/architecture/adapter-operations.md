# Adapter 操作目录

本页说明 Adapter 标准操作的契约来源、SDK 冻结的操作资格以及 Core 查询与执行操作的路径，面向修改 Adapter 操作、调试调用或命令菜单资格的贡献者。
更新时机：标准操作契约、资格冻结方式或操作目录查询路径变化时。

`contracts/adapterops` 维护标准操作、RPC 名称及从 protobuf 类型生成的 Schema，`contracts/debugapi` 维护管理调用的 JSON 契约；两者供 Core 与 SDK 共用。SDK 按注册表静态实例类型冻结接口能力和具体标准操作资格，命令同步与作用域菜单分别登记，目录、菜单配置和直接 RPC 共用这份资格；`adapter.operations` 通过原 Session 返回目录，remote wrapper 每次查询并复核实例代次。`sdk/debug` 只连接管理 HTTP API；Core 经既有消息服务和 Router 菜单 worker 执行，经上下文传递 trace 与实例绑定。`sdk/debug` 的释放保持 Core 运行。
