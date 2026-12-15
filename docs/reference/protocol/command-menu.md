# 命令菜单协议

本页说明 Core、插件与 Adapter 之间平台命令菜单的服务、消息、配置字段与就绪事件，面向实现菜单同步的 Adapter 作者与维护者。
更新时机：菜单服务、消息字段或就绪事件变化时。

SDK 用法见[命令登记](../sdk/command-registration.md#平台命令菜单)。

## 菜单服务与配置

Core→Adapter 的 `adapter.command.menu` 执行 set/get/delete；插件→Core 的 `core.command.menu` 执行 set/get/delete/status/sync，省略实例时取在途父调用的可信实例。两者使用 schema_version=1。

`AdapterInstanceStartResponse.command_menu=5` 为可选消息，缺失时沿用 `adapter.commands.sync`；其 CommandMenuConfig 含 bool auto_sync_commands=1、clear_commands_on_disable=2。

`CommandSpec.menu=14` 缺省 false。

## 共用消息

- `CommandMenuRequest{instance_id=1, operation=2, menu=3}`
- `CommandMenu{scope=1, language_code=2, commands=3}`
- `CommandMenuScope{type=1, chat_id=2, user_id=3}`
- `CommandMenuEntry{name=1, description=2}`
- `CommandMenuResponse{commands=1, config=2, ready=3, last_error=4, positions=5}`
- `CommandMenuPosition{scope=1, language_code=2, mode=3, owner_plugin_id=4}`

commands/positions 均 repeated。scope 类型为 default/chat/chat_administrators/chat_member，插件只开放后三种。非空 `chat_id` 使用 `类型:会话ID`，话题不进入 scope。

## 事件载荷

`EventPayload.kind` 包含 command_menu_ready=13，string 字段为 adapter_id=1、adapter_instance_id=2、account_id=3、chat_id=4。Core 定向发送 `bot.command_menu_ready`，空 chat_id 表示实例手动就绪，非空为类型化聊天 ID，表示聊天可用。

Adapter 上报标准事件仍沿用原白名单。定义见 [Adapter 协议](../../../contracts/proto/alonabot/v1/adapter.proto)、[路由](../../../contracts/proto/alonabot/v1/route.proto)与[消息](../../../contracts/proto/alonabot/v1/message.proto)，生命周期与准入见[命令菜单](https://alonabot.github.io/docs/tutorial/commands#平台命令菜单)。
